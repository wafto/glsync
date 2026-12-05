package handler

import (
	"fmt"
	"log"
	"sort"
	"strings"

	"github.com/ahmed-e-abdulaziz/glsync/code"
	"github.com/ahmed-e-abdulaziz/glsync/git"
)

// defaultPushEvery is how many commits are made between pushes, so a run that
// crashes or is interrupted keeps most of its progress.
const defaultPushEvery = 50

type Handler struct {
	codeClient code.CodeClient
	git        git.GitClient
	pushEvery  int
}

func NewHandler(codeClient code.CodeClient, gitClient git.GitClient) Handler {
	return Handler{codeClient, gitClient, defaultPushEvery}
}

// Execute syncs the user's accepted submissions to the git repo:
//
//  1. Read the sync state from the repo and fetch the solved questions
//  2. Fetch the latest accepted submission of each question attempted since the
//     last sync, dropping those whose accepted submission is already synced
//  3. Sort the submissions oldest first, so commits are made in chronological order
//  4. Fetch each submission's code and commit it, saving the state and pushing
//     every pushEvery commits
//  5. Save the state, push the rest and remove the local clone
func (h Handler) Execute() {
	r := &syncRun{Handler: h, state: parseSyncState(h.git.ReadFile(stateFile))}

	questions, err := h.codeClient.FetchQuestions()
	if err != nil {
		panic("Error while fetching questions: " + err.Error())
	}
	changed := r.changedQuestions(questions)
	log.Printf("User has %v solved questions, %v unchanged since the last sync. Fetching the latest accepted submission of the other %v next\n",
		len(questions), len(questions)-len(changed), len(changed))

	pending := r.fetchNewSubmissions(changed)
	sort.SliceStable(pending, func(i, j int) bool {
		return pending[i].submission.SubmittedAt.Before(pending[j].submission.SubmittedAt)
	})
	log.Printf("%d new submissions to sync, fetching their code and committing them next\n", len(pending))

	for idx, p := range pending {
		s := p.submission
		src, err := h.codeClient.FetchSubmissionCode(s)
		if code.IsAccessDenied(err) {
			r.saveStateAndPush() // keep what was committed before stopping
			panic("LeetCode denied access while fetching code: " + err.Error())
		}
		if err != nil {
			log.Printf("\tWarning: skipping question %v %v, couldn't fetch its code: %v\n", s.Id, s.Title, err)
			continue
		}
		if r.commit(s, src) {
			r.recordSynced(p)
		}
		log.Printf("\t%v%% questions committed. Committed question no. %v of total %v with ID: %v\n", int(float64(idx+1)/float64(len(pending))*100), idx+1, len(pending), s.Id)
		if r.unpushed >= h.pushEvery {
			r.saveStateAndPush()
		}
	}
	r.saveStateAndPush()
	if err := h.git.Cleanup(); err != nil {
		log.Println("Warning: " + err.Error())
	}
}

// syncRun holds the mutable state of a single Execute.
type syncRun struct {
	Handler
	state      *syncState
	stateDirty bool
	unpushed   int
}

type pendingSubmission struct {
	question   code.Question
	submission code.Submission
}

// changedQuestions drops questions that haven't been attempted since they were
// last synced, so they cost no requests.
func (r *syncRun) changedQuestions(questions []code.Question) []code.Question {
	changed := make([]code.Question, 0, len(questions))
	for _, q := range questions {
		synced, ok := r.state.Questions[q.TitleSlug]
		if ok && !q.LastSubmittedAt.After(synced.LastSubmittedAt) {
			continue
		}
		changed = append(changed, q)
	}
	return changed
}

// fetchNewSubmissions fetches the latest accepted submission (without code) of
// each question, skipping questions whose submission can't be fetched or is
// already synced.
func (r *syncRun) fetchNewSubmissions(questions []code.Question) []pendingSubmission {
	pending := make([]pendingSubmission, 0, len(questions))
	for idx, q := range questions {
		log.Printf("\tFetching latest accepted submission %d/%d for question: %v %v\n", idx+1, len(questions), q.Id, q.Title)
		s, err := r.codeClient.FetchLatestAcceptedSubmission(q)
		if code.IsAccessDenied(err) {
			panic("LeetCode denied access while fetching submissions: " + err.Error())
		}
		if err != nil {
			log.Printf("\tWarning: skipping question %v %v: %v\n", q.Id, q.Title, err)
			continue
		}
		if synced, ok := r.state.Questions[q.TitleSlug]; ok && synced.SubmissionId == s.SubmissionId {
			// Attempted again, but not accepted with new code: remember the check.
			synced.LastSubmittedAt = q.LastSubmittedAt
			r.state.Questions[q.TitleSlug] = synced
			r.stateDirty = true
			continue
		}
		pending = append(pending, pendingSubmission{q, s})
	}
	return pending
}

func (r *syncRun) recordSynced(p pendingSubmission) {
	r.state.Questions[p.question.TitleSlug] = syncedQuestion{
		SubmissionId:    p.submission.SubmissionId,
		SubmittedAt:     p.submission.SubmittedAt,
		LastSubmittedAt: p.question.LastSubmittedAt,
	}
	r.stateDirty = true
}

// commit writes s to the repo and commits it. It reports whether s is now in
// the repo: either committed, or unchanged because identical code was already
// there (e.g. synced by a version without the state file).
func (r *syncRun) commit(s code.Submission, src string) bool {
	// ex. s.Id="10", s.TitleSlug="binary-tree", s.Lang="go" then fileName = "10binary-tree.go"
	fileName := r.buildFileName(s.Id, s.TitleSlug, s.Lang)
	// ex. s.Id="10", s.Title="Binary Tree", then folderName = "10 Binary Tree"
	folderName := fmt.Sprintf("%v %v", s.Id, s.Title)
	// ex. s.Id="10", s.Title="Binary Tree", then commitName = "Code challenge submission for question: 10 Binary Tree"
	commitName := fmt.Sprintf("Code challenge submission for question: %v %v", s.Id, s.Title)
	err := r.git.Commit(folderName+"/"+fileName, src, commitName, s.SubmittedAt)
	if isNothingToCommit(err) {
		return true
	}
	if err != nil {
		log.Println("\t" + err.Error())
		log.Printf("\tEncountered an error while commiting the code for question with ID: %v\n", s.Id)
		return false
	}
	r.unpushed++
	return true
}

// saveStateAndPush commits the sync state if it changed, then pushes if there
// are unpushed commits. It panics if either fails.
func (r *syncRun) saveStateAndPush() {
	if r.stateDirty {
		err := r.git.Commit(stateFile, r.state.marshal(), stateCommitMessage, r.state.latestSubmittedAt())
		if err != nil && !isNothingToCommit(err) {
			panic("Encountered an error while committing " + stateFile + ": " + err.Error())
		}
		if err == nil {
			r.unpushed++
		}
		r.stateDirty = false
	}
	if r.unpushed == 0 {
		return
	}
	log.Printf("Pushing %d commits\n", r.unpushed)
	if err := r.git.Push(); err != nil {
		panic("Encountered an error while pushing to git, exiting... " + err.Error())
	}
	r.unpushed = 0
}

func isNothingToCommit(err error) bool {
	return err != nil && strings.Contains(err.Error(), "nothing to commit")
}

// Takes the id, titleSlug and lang to return the fileName
//
// It will follow the format <id><titleSlug>.<langExtension>
//
// It figures out the lang extension using its internal langFileExtension map,
// falling back to "txt" for languages it doesn't know. The map is keyed by
// LeetCode's lang names; add new languages here.
func (Handler) buildFileName(id, titleSlug, lang string) string {
	langFileExtension := map[string]string{
		"cpp":        "cpp",
		"java":       "java",
		"python":     "py",
		"python3":    "py",
		"pythondata": "py", // Pandas problems
		"mysql":      "sql",
		"mssql":      "sql",
		"oraclesql":  "sql",
		"c":          "c",
		"csharp":     "cs",
		"javascript": "js",
		"typescript": "ts",
		"bash":       "sh",
		"php":        "php",
		"swift":      "swift",
		"kotlin":     "kt",
		"dart":       "dart",
		"golang":     "go",
		"ruby":       "rb",
		"scala":      "scala",
		"rust":       "rs",
		"racket":     "rkt",
		"erlang":     "erl",
		"elixir":     "ex",
		"postgresql": "sql",
	}
	ext, ok := langFileExtension[lang]
	if !ok {
		log.Printf("\tUnknown language %q for question %v, saving it with a .txt extension\n", lang, id)
		ext = "txt"
	}
	return fmt.Sprintf("%s%s.%s", id, titleSlug, ext)
}
