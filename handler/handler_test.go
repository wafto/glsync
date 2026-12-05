package handler

import (
	"errors"
	"fmt"
	"io/fs"
	"testing"
	"time"

	"github.com/ahmed-e-abdulaziz/glsync/code"
	"github.com/ahmed-e-abdulaziz/glsync/mocks/mock_code"
	"github.com/ahmed-e-abdulaziz/glsync/mocks/mock_git"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
)

func TestExecuteCommitsOldestSubmissionFirst(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	qs, subs := stubQuestionsAndSubmissions()
	gomock.InOrder(
		mockGit.EXPECT().ReadFile(stateFile).Return(nil, fs.ErrNotExist),
		mockCode.EXPECT().FetchQuestions().Return(qs, nil),
		mockCode.EXPECT().FetchLatestAcceptedSubmission(qs[0]).Return(subs[0], nil),
		mockCode.EXPECT().FetchLatestAcceptedSubmission(qs[1]).Return(subs[1], nil),
		// "Add Two Numbers" was accepted before "Two Sum", so it is committed first
		mockCode.EXPECT().FetchSubmissionCode(subs[1]).Return("code 2", nil),
		mockGit.EXPECT().
			Commit("2 Add Two Numbers/2add-two-numbers.go", "code 2", "Code challenge submission for question: 2 Add Two Numbers", subs[1].SubmittedAt).
			Return(nil),
		mockCode.EXPECT().FetchSubmissionCode(subs[0]).Return("code 1", nil),
		mockGit.EXPECT().
			Commit("1 Two Sum/1two-sum.go", "code 1", "Code challenge submission for question: 1 Two Sum", subs[0].SubmittedAt).
			Return(nil),
		// the state is saved, dated at the newest submission rather than today
		mockGit.EXPECT().Commit(stateFile, gomock.Any(), stateCommitMessage, subs[0].SubmittedAt).
			DoAndReturn(func(_, content, _ string, _ time.Time) error {
				state := parseSyncState([]byte(content), nil)
				assert.Equal(t, map[string]syncedQuestion{
					"two-sum":         {SubmissionId: "101", SubmittedAt: subs[0].SubmittedAt, LastSubmittedAt: qs[0].LastSubmittedAt},
					"add-two-numbers": {SubmissionId: "102", SubmittedAt: subs[1].SubmittedAt, LastSubmittedAt: qs[1].LastSubmittedAt},
				}, withUTC(state.Questions))
				return nil
			}),
		mockGit.EXPECT().Push().Return(nil),
		mockGit.EXPECT().Cleanup().Return(nil),
	)

	NewHandler(mockCode, mockGit).Execute()
}

func TestExecuteSkipsQuestionsNotAttemptedSinceLastSync(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	qs, subs := stubQuestionsAndSubmissions()
	expectState(mockGit, map[string]syncedQuestion{
		"two-sum": {SubmissionId: "101", SubmittedAt: subs[0].SubmittedAt, LastSubmittedAt: qs[0].LastSubmittedAt},
	})
	mockCode.EXPECT().FetchQuestions().Return(qs, nil)
	// no requests at all for two-sum
	mockCode.EXPECT().FetchLatestAcceptedSubmission(qs[1]).Return(subs[1], nil)
	mockCode.EXPECT().FetchSubmissionCode(subs[1]).Return("code 2", nil)
	mockGit.EXPECT().Commit("2 Add Two Numbers/2add-two-numbers.go", "code 2", gomock.Any(), gomock.Any()).Return(nil)
	expectStateCommitAndPush(mockGit)

	NewHandler(mockCode, mockGit).Execute()
}

func TestExecuteSkipsCodeFetchWhenAcceptedSubmissionIsAlreadySynced(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	qs, subs := stubQuestionsAndSubmissions()
	qs = qs[:1]
	// attempted again since the last sync, but the latest accepted submission is the same
	expectState(mockGit, map[string]syncedQuestion{
		"two-sum": {SubmissionId: "101", SubmittedAt: subs[0].SubmittedAt, LastSubmittedAt: qs[0].LastSubmittedAt.Add(-time.Hour)},
	})
	mockCode.EXPECT().FetchQuestions().Return(qs, nil)
	mockCode.EXPECT().FetchLatestAcceptedSubmission(qs[0]).Return(subs[0], nil)
	// no code fetch or code commit; the newer attempt time is recorded in the state
	mockGit.EXPECT().Commit(stateFile, gomock.Any(), stateCommitMessage, gomock.Any()).
		DoAndReturn(func(_, content, _ string, _ time.Time) error {
			state := parseSyncState([]byte(content), nil)
			assert.True(t, qs[0].LastSubmittedAt.Equal(state.Questions["two-sum"].LastSubmittedAt))
			return nil
		})
	mockGit.EXPECT().Push().Return(nil)
	mockGit.EXPECT().Cleanup().Return(nil)

	NewHandler(mockCode, mockGit).Execute()
}

func TestExecuteRefetchesWhenANewSubmissionWasAccepted(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	qs, subs := stubQuestionsAndSubmissions()
	qs, subs = qs[:1], subs[:1]
	expectState(mockGit, map[string]syncedQuestion{
		"two-sum": {SubmissionId: "50", LastSubmittedAt: qs[0].LastSubmittedAt.Add(-time.Hour)},
	})
	expectFetches(mockCode, qs, subs)
	mockGit.EXPECT().Commit("1 Two Sum/1two-sum.go", "code 1", gomock.Any(), gomock.Any()).Return(nil)
	expectStateCommitAndPush(mockGit)

	NewHandler(mockCode, mockGit).Execute()
}

func TestExecuteRecordsUnchangedCodeWithoutCommittingIt(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	// e.g. a repo synced by a version without the state file
	qs, subs := stubQuestionsAndSubmissions()
	mockGit.EXPECT().ReadFile(stateFile).Return(nil, fs.ErrNotExist)
	expectFetches(mockCode, qs, subs)
	mockGit.EXPECT().Commit(gomock.Not(stateFile), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(errors.New("nothing to commit, working tree clean")).Times(2)
	expectStateCommitAndPush(mockGit) // only the state commit is pushed

	NewHandler(mockCode, mockGit).Execute()
}

func TestExecuteDoesNothingWhenEverythingIsSynced(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	qs, _ := stubQuestionsAndSubmissions()
	expectState(mockGit, map[string]syncedQuestion{
		"two-sum":         {SubmissionId: "101", LastSubmittedAt: qs[0].LastSubmittedAt},
		"add-two-numbers": {SubmissionId: "102", LastSubmittedAt: qs[1].LastSubmittedAt},
	})
	mockCode.EXPECT().FetchQuestions().Return(qs, nil)
	mockGit.EXPECT().Cleanup().Return(nil)
	// no fetches, commits or pushes

	NewHandler(mockCode, mockGit).Execute()
}

func TestExecuteSyncsEverythingWhenStateIsCorrupt(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	qs, subs := stubQuestionsAndSubmissions()
	mockGit.EXPECT().ReadFile(stateFile).Return([]byte("{not json"), nil)
	expectFetches(mockCode, qs, subs)
	mockGit.EXPECT().Commit(gomock.Not(stateFile), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).Times(2)
	expectStateCommitAndPush(mockGit)

	NewHandler(mockCode, mockGit).Execute()
}

func TestExecuteShouldPanicWhenFetchQuestionsFails(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()
	mockGit.EXPECT().ReadFile(stateFile).Return(nil, fs.ErrNotExist)
	mockCode.EXPECT().FetchQuestions().Return(nil, errors.New("mock error"))

	assert.Panics(t, func() { NewHandler(mockCode, mockGit).Execute() })
}

func TestExecuteShouldSkipQuestionsWhoseSubmissionCantBeFetched(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	qs, subs := stubQuestionsAndSubmissions()
	mockGit.EXPECT().ReadFile(stateFile).Return(nil, fs.ErrNotExist)
	mockCode.EXPECT().FetchQuestions().Return(qs, nil)
	mockCode.EXPECT().FetchLatestAcceptedSubmission(qs[0]).Return(code.Submission{}, errors.New("no submissions"))
	mockCode.EXPECT().FetchLatestAcceptedSubmission(qs[1]).Return(subs[1], nil)
	mockCode.EXPECT().FetchSubmissionCode(subs[1]).Return("code 2", nil)
	mockGit.EXPECT().Commit("2 Add Two Numbers/2add-two-numbers.go", "code 2", gomock.Any(), gomock.Any()).Return(nil)
	mockGit.EXPECT().Commit(stateFile, gomock.Any(), stateCommitMessage, gomock.Any()).
		DoAndReturn(func(_, content, _ string, _ time.Time) error {
			state := parseSyncState([]byte(content), nil)
			assert.NotContains(t, state.Questions, "two-sum") // retried next run
			return nil
		})
	mockGit.EXPECT().Push().Return(nil)
	mockGit.EXPECT().Cleanup().Return(nil)

	NewHandler(mockCode, mockGit).Execute()
}

func TestExecuteShouldStopWithoutCommittingWhenAccessIsDeniedFetchingSubmissions(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	qs, _ := stubQuestionsAndSubmissions()
	mockGit.EXPECT().ReadFile(stateFile).Return(nil, fs.ErrNotExist)
	mockCode.EXPECT().FetchQuestions().Return(qs, nil)
	mockCode.EXPECT().FetchLatestAcceptedSubmission(qs[0]).Return(code.Submission{}, accessDeniedErr())
	// no further fetches, commits or pushes

	assert.Panics(t, func() { NewHandler(mockCode, mockGit).Execute() })
}

func TestExecuteShouldPushCommittedWorkWhenAccessIsDeniedFetchingCode(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	qs, subs := stubQuestionsAndSubmissions()
	gomock.InOrder(
		mockGit.EXPECT().ReadFile(stateFile).Return(nil, fs.ErrNotExist),
		mockCode.EXPECT().FetchQuestions().Return(qs, nil),
		mockCode.EXPECT().FetchLatestAcceptedSubmission(qs[0]).Return(subs[0], nil),
		mockCode.EXPECT().FetchLatestAcceptedSubmission(qs[1]).Return(subs[1], nil),
		mockCode.EXPECT().FetchSubmissionCode(subs[1]).Return("code 2", nil),
		mockGit.EXPECT().Commit("2 Add Two Numbers/2add-two-numbers.go", gomock.Any(), gomock.Any(), gomock.Any()).Return(nil),
		mockCode.EXPECT().FetchSubmissionCode(subs[0]).Return("", accessDeniedErr()),
		// the first commit isn't lost, and the next run resumes after it
		mockGit.EXPECT().Commit(stateFile, gomock.Any(), stateCommitMessage, gomock.Any()).Return(nil),
		mockGit.EXPECT().Push().Return(nil),
	)

	assert.Panics(t, func() { NewHandler(mockCode, mockGit).Execute() })
}

func TestExecuteShouldContinueWhenACommitFails(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	qs, subs := stubQuestionsAndSubmissions()
	mockGit.EXPECT().ReadFile(stateFile).Return(nil, fs.ErrNotExist)
	expectFetches(mockCode, qs, subs)
	mockGit.EXPECT().Commit("2 Add Two Numbers/2add-two-numbers.go", gomock.Any(), gomock.Any(), gomock.Any()).
		Return(errors.New("commit failed"))
	mockGit.EXPECT().Commit("1 Two Sum/1two-sum.go", gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
	mockGit.EXPECT().Commit(stateFile, gomock.Any(), stateCommitMessage, gomock.Any()).
		DoAndReturn(func(_, content, _ string, _ time.Time) error {
			state := parseSyncState([]byte(content), nil)
			assert.NotContains(t, state.Questions, "add-two-numbers") // retried next run
			assert.Contains(t, state.Questions, "two-sum")
			return nil
		})
	mockGit.EXPECT().Push().Return(nil)
	mockGit.EXPECT().Cleanup().Return(nil)

	NewHandler(mockCode, mockGit).Execute()
}

func TestExecuteShouldPanicWhenPushFails(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	qs, subs := stubQuestionsAndSubmissions()
	mockGit.EXPECT().ReadFile(stateFile).Return(nil, fs.ErrNotExist)
	expectFetches(mockCode, qs, subs)
	mockGit.EXPECT().Commit(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).Times(3)
	mockGit.EXPECT().Push().Return(errors.New("push failed"))

	assert.Panics(t, func() { NewHandler(mockCode, mockGit).Execute() })
}

func TestExecuteShouldSaveStateAndPushEveryPushEveryCommits(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	var qs []code.Question
	var subs []code.Submission
	for i := 1; i <= 5; i++ {
		q := code.Question{Id: fmt.Sprint(i), Title: fmt.Sprint("Q", i), TitleSlug: fmt.Sprint("q", i)}
		qs = append(qs, q)
		subs = append(subs, code.Submission{Id: q.Id, Title: q.Title, TitleSlug: q.TitleSlug,
			SubmissionId: fmt.Sprint(100 + i), SubmittedAt: time.Unix(int64(i), 0), Lang: "golang"})
	}
	mockGit.EXPECT().ReadFile(stateFile).Return(nil, fs.ErrNotExist)
	expectFetches(mockCode, qs, subs)
	codeCommit := func(times int) *gomock.Call {
		return mockGit.EXPECT().Commit(gomock.Not(stateFile), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).Times(times)
	}
	stateCommit := func() *gomock.Call {
		return mockGit.EXPECT().Commit(stateFile, gomock.Any(), stateCommitMessage, gomock.Any()).Return(nil)
	}
	gomock.InOrder(
		codeCommit(2), stateCommit(), mockGit.EXPECT().Push().Return(nil),
		codeCommit(2), stateCommit(), mockGit.EXPECT().Push().Return(nil),
		codeCommit(1), stateCommit(), mockGit.EXPECT().Push().Return(nil),
		mockGit.EXPECT().Cleanup().Return(nil),
	)

	h := NewHandler(mockCode, mockGit)
	h.pushEvery = 2
	h.Execute()
}

func TestStateRoundTrip(t *testing.T) {
	s := newSyncState()
	s.Questions["two-sum"] = syncedQuestion{SubmissionId: "1", SubmittedAt: time.Unix(10, 0).UTC(), LastSubmittedAt: time.Unix(20, 0).UTC()}

	parsed := parseSyncState([]byte(s.marshal()), nil)

	assert.Equal(t, s, parsed)
	assert.Equal(t, time.Unix(10, 0).UTC(), parsed.latestSubmittedAt())
}

func TestStateWithUnknownVersionIsIgnored(t *testing.T) {
	parsed := parseSyncState([]byte(`{"version": 99, "questions": {"two-sum": {}}}`), nil)

	assert.Empty(t, parsed.Questions)
}

func expectState(mockGit *mock_git.MockGitClient, questions map[string]syncedQuestion) {
	state := newSyncState()
	state.Questions = questions
	mockGit.EXPECT().ReadFile(stateFile).Return([]byte(state.marshal()), nil)
}

func expectStateCommitAndPush(mockGit *mock_git.MockGitClient) {
	mockGit.EXPECT().Commit(stateFile, gomock.Any(), stateCommitMessage, gomock.Any()).Return(nil)
	mockGit.EXPECT().Push().Return(nil)
	mockGit.EXPECT().Cleanup().Return(nil)
}

// expectFetches expects each question's submission and code to be fetched once, in any order.
func expectFetches(mockCode *mock_code.MockCodeClient, qs []code.Question, subs []code.Submission) {
	mockCode.EXPECT().FetchQuestions().Return(qs, nil)
	for i := range qs {
		mockCode.EXPECT().FetchLatestAcceptedSubmission(qs[i]).Return(subs[i], nil)
		mockCode.EXPECT().FetchSubmissionCode(subs[i]).Return("code "+subs[i].Id, nil)
	}
}

func accessDeniedErr() error {
	return fmt.Errorf("%w (HTTP 403)", code.ErrAccessDenied)
}

func withUTC(qs map[string]syncedQuestion) map[string]syncedQuestion {
	for k, q := range qs {
		q.SubmittedAt, q.LastSubmittedAt = q.SubmittedAt.UTC(), q.LastSubmittedAt.UTC()
		qs[k] = q
	}
	return qs
}

func stubQuestionsAndSubmissions() ([]code.Question, []code.Submission) {
	qs := []code.Question{
		{Id: "1", Title: "Two Sum", TitleSlug: "two-sum", LastSubmittedAt: parseRFC3339("2025-01-05T00:00:00Z")},
		{Id: "2", Title: "Add Two Numbers", TitleSlug: "add-two-numbers", LastSubmittedAt: parseRFC3339("2024-12-15T00:00:00Z")},
	}
	subs := []code.Submission{
		{Id: "1", Title: "Two Sum", TitleSlug: "two-sum", SubmissionId: "101",
			SubmittedAt: parseRFC3339("2024-12-31T00:00:00Z"), Lang: "golang"},
		{Id: "2", Title: "Add Two Numbers", TitleSlug: "add-two-numbers", SubmissionId: "102",
			SubmittedAt: parseRFC3339("2024-12-15T00:00:00Z"), Lang: "golang"},
	}
	return qs, subs
}

func initMocks(t *testing.T) (*gomock.Controller, *mock_code.MockCodeClient, *mock_git.MockGitClient) {
	ctrl := gomock.NewController(t)
	return ctrl, mock_code.NewMockCodeClient(ctrl), mock_git.NewMockGitClient(ctrl)
}

func parseRFC3339(timeString string) time.Time {
	timestamp, _ := time.Parse(time.RFC3339, timeString)
	return timestamp
}

func TestBuildFileName(t *testing.T) {
	h := Handler{}
	cases := map[string]string{
		"golang":     "1two-sum.go",
		"python3":    "1two-sum.py",
		"pythondata": "1two-sum.py",
		"cobol":      "1two-sum.txt", // unknown language falls back to .txt
		"":           "1two-sum.txt",
	}
	for lang, want := range cases {
		if got := h.buildFileName("1", "two-sum", lang); got != want {
			t.Errorf("buildFileName(lang=%q) = %q, want %q", lang, got, want)
		}
	}
}
