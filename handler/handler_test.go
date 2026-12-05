package handler

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/ahmed-e-abdulaziz/glsync/code"
	"github.com/ahmed-e-abdulaziz/glsync/mocks/mock_code"
	"github.com/ahmed-e-abdulaziz/glsync/mocks/mock_git"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
)

func accessDeniedErr() error {
	return fmt.Errorf("%w (HTTP 403)", code.ErrAccessDenied)
}

func TestExecuteCommitsOldestSubmissionFirst(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	qs, subs := stubQuestionsAndSubmissions()
	gomock.InOrder(
		mockCode.EXPECT().FetchQuestions().Return(qs, nil),
		mockCode.EXPECT().FetchLatestAcceptedSubmission(qs[0]).Return(subs[0], nil),
		mockCode.EXPECT().FetchLatestAcceptedSubmission(qs[1]).Return(subs[1], nil),
		// "Add Two Numbers" was accepted before "Two Sum", so it is committed first
		mockCode.EXPECT().FetchSubmissionCode(subs[1]).Return("code 2", nil),
		mockGit.EXPECT().
			Commit("2 Add Two Numbers", "2add-two-numbers.go", "code 2", "Code challenge submission for question: 2 Add Two Numbers", subs[1].SubmittedAt).
			Return(nil),
		mockCode.EXPECT().FetchSubmissionCode(subs[0]).Return("code 1", nil),
		mockGit.EXPECT().
			Commit("1 Two Sum", "1two-sum.go", "code 1", "Code challenge submission for question: 1 Two Sum", subs[0].SubmittedAt).
			Return(nil),
		mockGit.EXPECT().Push().Return(nil),
		mockGit.EXPECT().Cleanup().Return(nil),
	)

	NewHandler(mockCode, mockGit).Execute()
}

func TestExecuteShouldPanicWhenFetchQuestionsFails(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()
	mockCode.EXPECT().FetchQuestions().Return(nil, errors.New("mock error"))

	assert.Panics(t, func() { NewHandler(mockCode, mockGit).Execute() })
}

func TestExecuteShouldSkipQuestionsWhoseSubmissionCantBeFetched(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	qs, subs := stubQuestionsAndSubmissions()
	mockCode.EXPECT().FetchQuestions().Return(qs, nil)
	mockCode.EXPECT().FetchLatestAcceptedSubmission(qs[0]).Return(code.Submission{}, errors.New("no submissions"))
	mockCode.EXPECT().FetchLatestAcceptedSubmission(qs[1]).Return(subs[1], nil)
	mockCode.EXPECT().FetchSubmissionCode(subs[1]).Return("code 2", nil)
	mockGit.EXPECT().Commit("2 Add Two Numbers", gomock.Any(), "code 2", gomock.Any(), gomock.Any()).Return(nil)
	mockGit.EXPECT().Push().Return(nil)
	mockGit.EXPECT().Cleanup().Return(nil)

	NewHandler(mockCode, mockGit).Execute()
}

func TestExecuteShouldStopWithoutCommittingWhenAccessIsDeniedFetchingSubmissions(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	qs, _ := stubQuestionsAndSubmissions()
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
		mockCode.EXPECT().FetchQuestions().Return(qs, nil),
		mockCode.EXPECT().FetchLatestAcceptedSubmission(qs[0]).Return(subs[0], nil),
		mockCode.EXPECT().FetchLatestAcceptedSubmission(qs[1]).Return(subs[1], nil),
		mockCode.EXPECT().FetchSubmissionCode(subs[1]).Return("code 2", nil),
		mockGit.EXPECT().Commit("2 Add Two Numbers", gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil),
		mockCode.EXPECT().FetchSubmissionCode(subs[0]).Return("", accessDeniedErr()),
		mockGit.EXPECT().Push().Return(nil), // the first commit isn't lost
	)

	assert.Panics(t, func() { NewHandler(mockCode, mockGit).Execute() })
}

func TestExecuteShouldContinueWhenACommitFails(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	qs, subs := stubQuestionsAndSubmissions()
	expectFetches(mockCode, qs, subs)
	mockGit.EXPECT().Commit("2 Add Two Numbers", gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(errors.New("commit failed"))
	mockGit.EXPECT().Commit("1 Two Sum", gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
	mockGit.EXPECT().Push().Return(nil)
	mockGit.EXPECT().Cleanup().Return(nil)

	NewHandler(mockCode, mockGit).Execute()
}

func TestExecuteShouldNotPushWhenNothingChanged(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	qs, subs := stubQuestionsAndSubmissions()
	expectFetches(mockCode, qs, subs)
	mockGit.EXPECT().Commit(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(errors.New("nothing to commit, working tree clean")).Times(2)
	mockGit.EXPECT().Cleanup().Return(nil)
	// no Push

	NewHandler(mockCode, mockGit).Execute()
}

func TestExecuteShouldPanicWhenPushFails(t *testing.T) {
	ctrl, mockCode, mockGit := initMocks(t)
	defer ctrl.Finish()

	qs, subs := stubQuestionsAndSubmissions()
	expectFetches(mockCode, qs, subs)
	mockGit.EXPECT().Commit(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).Times(2)
	mockGit.EXPECT().Push().Return(errors.New("push failed"))

	assert.Panics(t, func() { NewHandler(mockCode, mockGit).Execute() })
}

func TestExecuteShouldPushEveryPushEveryCommits(t *testing.T) {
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
	expectFetches(mockCode, qs, subs)
	commit := mockGit.EXPECT().Commit(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
	gomock.InOrder(
		commit.Times(2), mockGit.EXPECT().Push().Return(nil),
		mockGit.EXPECT().Commit(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).Times(2),
		mockGit.EXPECT().Push().Return(nil),
		mockGit.EXPECT().Commit(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil),
		mockGit.EXPECT().Push().Return(nil),
		mockGit.EXPECT().Cleanup().Return(nil),
	)

	h := NewHandler(mockCode, mockGit)
	h.pushEvery = 2
	h.Execute()
}

// expectFetches expects each question's submission and code to be fetched once, in any order.
func expectFetches(mockCode *mock_code.MockCodeClient, qs []code.Question, subs []code.Submission) {
	mockCode.EXPECT().FetchQuestions().Return(qs, nil)
	for i := range qs {
		mockCode.EXPECT().FetchLatestAcceptedSubmission(qs[i]).Return(subs[i], nil)
		mockCode.EXPECT().FetchSubmissionCode(subs[i]).Return("code "+subs[i].Id, nil)
	}
}

func stubQuestionsAndSubmissions() ([]code.Question, []code.Submission) {
	qs := []code.Question{
		{Id: "1", Title: "Two Sum", TitleSlug: "two-sum", LastSubmittedAt: parseRFC3339("2025-01-05T00:00:00+02:00")},
		{Id: "2", Title: "Add Two Numbers", TitleSlug: "add-two-numbers", LastSubmittedAt: parseRFC3339("2024-12-15T00:00:00+02:00")},
	}
	subs := []code.Submission{
		{Id: "1", Title: "Two Sum", TitleSlug: "two-sum", SubmissionId: "101",
			SubmittedAt: parseRFC3339("2024-12-31T00:00:00+02:00"), Lang: "golang"},
		{Id: "2", Title: "Add Two Numbers", TitleSlug: "add-two-numbers", SubmissionId: "102",
			SubmittedAt: parseRFC3339("2024-12-15T00:00:00+02:00"), Lang: "golang"},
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
