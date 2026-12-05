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
//  1. Fetch the solved questions and the latest accepted submission of each
//  2. Sort the submissions oldest first, so commits are made in chronological order
//  3. Fetch each submission's code and commit it, pushing every pushEvery commits
//  4. Push the rest and remove the local clone
func (h Handler) Execute() {
	questions, err := h.codeClient.FetchQuestions()
	if err != nil {
		panic("Error while fetching questions: " + err.Error())
	}
	log.Printf("User has %v solved questions, fetching their latest accepted submissions next\n", len(questions))

	submissions := h.fetchSubmissions(questions)
	sort.SliceStable(submissions, func(i, j int) bool {
		return submissions[i].SubmittedAt.Before(submissions[j].SubmittedAt)
	})
	log.Printf("Fetched %d/%d submissions, fetching their code and committing them next\n", len(submissions), len(questions))

	unpushed := 0
	for idx, s := range submissions {
		src, err := h.codeClient.FetchSubmissionCode(s)
		if code.IsAccessDenied(err) {
			h.push(unpushed) // keep what was committed before stopping
			panic("LeetCode denied access while fetching code: " + err.Error())
		}
		if err != nil {
			log.Printf("\tWarning: skipping question %v %v, couldn't fetch its code: %v\n", s.Id, s.Title, err)
			continue
		}
		if h.commit(s, src) {
			unpushed++
		}
		log.Printf("\t%v%% questions committed. Committed question no. %v of total %v with ID: %v\n", int(float64(idx+1)/float64(len(submissions))*100), idx+1, len(submissions), s.Id)
		if unpushed >= h.pushEvery {
			h.push(unpushed)
			unpushed = 0
		}
	}
	h.push(unpushed)
	if err := h.git.Cleanup(); err != nil {
		log.Println("Warning: " + err.Error())
	}
}

// fetchSubmissions fetches the latest accepted submission (without code) of
// each question, skipping questions whose submission can't be fetched.
func (h Handler) fetchSubmissions(questions []code.Question) []code.Submission {
	submissions := make([]code.Submission, 0, len(questions))
	for idx, q := range questions {
		log.Printf("\tFetching latest accepted submission %d/%d for question: %v %v\n", idx+1, len(questions), q.Id, q.Title)
		s, err := h.codeClient.FetchLatestAcceptedSubmission(q)
		if code.IsAccessDenied(err) {
			panic("LeetCode denied access while fetching submissions: " + err.Error())
		}
		if err != nil {
			log.Printf("\tWarning: skipping question %v %v: %v\n", q.Id, q.Title, err)
			continue
		}
		submissions = append(submissions, s)
	}
	return submissions
}

// commit writes s to the repo and commits it. It reports whether a new commit
// was made; resubmitting identical code makes none.
func (h Handler) commit(s code.Submission, src string) bool {
	// ex. s.Id="10", s.TitleSlug="binary-tree", s.Lang="go" then fileName = "10binary-tree.go"
	fileName := h.buildFileName(s.Id, s.TitleSlug, s.Lang)
	// ex. s.Id="10", s.Title="Binary Tree", then folderName = "10 Binary Tree"
	folderName := fmt.Sprintf("%v %v", s.Id, s.Title)
	// ex. s.Id="10", s.Title="Binary Tree", then commitName = "Code challenge submission for question: 10 Binary Tree"
	commitName := fmt.Sprintf("Code challenge submission for question: %v %v", s.Id, s.Title)
	err := h.git.Commit(folderName, fileName, src, commitName, s.SubmittedAt)
	if err != nil {
		if !strings.Contains(err.Error(), "nothing to commit") {
			log.Println("\t" + err.Error())
			log.Printf("\tEncountered an error while commiting the code for question with ID: %v\n", s.Id)
		}
		return false
	}
	return true
}

// push pushes if there are unpushed commits, and panics if that fails.
func (h Handler) push(unpushed int) {
	if unpushed == 0 {
		return
	}
	log.Printf("Pushing %d commits\n", unpushed)
	if err := h.git.Push(); err != nil {
		panic("Encountered an error while pushing to git, exiting... " + err.Error())
	}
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
