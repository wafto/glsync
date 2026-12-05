package integration_test

import (
	_ "embed"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/ahmed-e-abdulaziz/glsync/cmd"
	"github.com/ahmed-e-abdulaziz/glsync/code"
	"github.com/ahmed-e-abdulaziz/glsync/config"
	"github.com/ahmed-e-abdulaziz/glsync/git"
	"github.com/ahmed-e-abdulaziz/glsync/handler"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var questionSubmissionListResponse, _ = os.ReadFile("../code/leetcode-testdata/leetcode-responses/question-submission-list-response.json")

var submissionDetailsResponse, _ = os.ReadFile("../code/leetcode-testdata/leetcode-responses/submission-details-response.json")

var userProgressQuestionListResponse, _ = os.ReadFile("../code/leetcode-testdata/leetcode-responses/user-progress-question-list-response.json")

var userProgressQuestionListCalled, submissionListCalled, submissionDetailsCalled bool

func TestLeetCodeGitIntegration(t *testing.T) {
	// Given
	mockLeetCodeUrl := initMockLeetCode(t)
	mockGitRepoUrl := initStubRepo(t)
	os.Args = append(os.Args, "-lc-cookie=eyJhbGciOiJIUzI1NiJ9.eyJuYW1lIjoiWW91IGZvdW5kIGEgc2VjcmV0ISJ9.bg7oA5pFvtjAn1cXW7RRVhl0MUpJqmb90AUiRjh5XHY") // Fake but valid JWT, like LeetCode's cookie
	os.Args = append(os.Args, "-repo-url="+mockGitRepoUrl)
	defer os.RemoveAll("repo")

	// When
	cmd.Execute(mockLeetCodeUrl)

	// Then
	// Assert LeetCode called as expected
	assert.True(t, userProgressQuestionListCalled)
	assert.True(t, submissionListCalled)
	assert.True(t, submissionDetailsCalled)

	// Assert the Git push worked successfully
	expectedTimestamp, _ := time.Parse("2006-01-02 15:04:05 -0700", "2024-12-28 17:25:31 +0000")
	actualTimestamp, message := getCommitTimeAndMessage(t, mockGitRepoUrl, "HEAD~1")
	assert.Equal(t, expectedTimestamp, actualTimestamp)
	assert.Equal(t, "Code challenge submission for question: 128 Longest Consecutive Sequence", message)

	// Assert the sync state was committed last, dated at the submission rather than today
	stateTimestamp, stateMessage := getCommitTimeAndMessage(t, mockGitRepoUrl, "HEAD")
	assert.Equal(t, expectedTimestamp, stateTimestamp)
	assert.Equal(t, "Update glsync sync state", stateMessage)
	state, err := exec.Command("git", "-C", mockGitRepoUrl, "show", "HEAD:.glsync.json").CombinedOutput()
	require.NoError(t, err, string(state))
	assert.Contains(t, string(state), `"longest-consecutive-sequence"`)
	assert.Contains(t, string(state), `"submissionId": "1490835403"`)

	// When run again with nothing new on LeetCode
	userProgressQuestionListCalled, submissionListCalled, submissionDetailsCalled = false, false, false
	cfg := config.Config{LcCookie: "COOKIE", RepoUrl: mockGitRepoUrl}
	handler.NewHandler(code.NewLeetCode(cfg, mockLeetCodeUrl), git.NewGitCli(cfg)).Execute()

	// Then the cached state skips every submission request, and nothing is committed
	assert.True(t, userProgressQuestionListCalled)
	assert.False(t, submissionListCalled)
	assert.False(t, submissionDetailsCalled)
	commitCount, err := exec.Command("git", "-C", mockGitRepoUrl, "rev-list", "--count", "HEAD").CombinedOutput()
	require.NoError(t, err)
	assert.Equal(t, "2", strings.TrimSpace(string(commitCount)))
}

func initMockLeetCode(t *testing.T) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqBody, _ := io.ReadAll(r.Body)
		if strings.Contains(string(reqBody), "userProgressQuestionList") {
			userProgressQuestionListCalled = true
			_, err := w.Write(userProgressQuestionListResponse)
			if err != nil {
				t.Fatal("Couldn't write userProgressQuestionListResponse to response correctly")
			}
		}
		if strings.Contains(string(reqBody), "submissionList") {
			submissionListCalled = true
			_, err := w.Write(questionSubmissionListResponse)
			if err != nil {
				t.Fatal("Couldn't write questionSubmissionListResponse to response correctly")
			}
		}
		if strings.Contains(string(reqBody), "submissionDetails") {
			submissionDetailsCalled = true
			_, err := w.Write(submissionDetailsResponse)
			if err != nil {
				t.Fatal("Couldn't write submissionDetailsResponse to response correctly")
			}
		}
	}))
	testUrl := "http://" + server.Listener.Addr().String()
	return testUrl
}

// Creates a simple folder with git init inside to create a repo
func initStubRepo(t *testing.T) string {
	repoPath := "repo/test.git"
	err := os.MkdirAll(repoPath, os.ModePerm)
	require.NoError(t, err)
	err = exec.Command("git", "init", "--bare", repoPath).Run()
	require.NoError(t, err)
	return repoPath
}

func getCommitTimeAndMessage(t *testing.T, repoPath, rev string) (time.Time, string) {
	// git log --pretty=format:'%ad|%s'" --date=iso
	logOutputBytes, err := exec.Command("git", "-C", repoPath, "log", "-1", "--pretty=format:'%ad|%s'", "--date=iso", rev).CombinedOutput()
	if err != nil {
		t.Fatal("Failed to do git log command ", logOutputBytes, err)
	}
	logOutput := string(logOutputBytes)
	logOutput = logOutput[1 : len(logOutput)-1]
	commitMessageAndDate := strings.Split(string(logOutput), "|")
	actualTimestamp, _ := time.Parse("2006-01-02 15:04:05 -0700", strings.TrimSpace(commitMessageAndDate[0]))
	actualCommitMessage := commitMessageAndDate[1] // not trimmed: a leading space would mean -m was passed with its value glued on
	return actualTimestamp, actualCommitMessage
}
