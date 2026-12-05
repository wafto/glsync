package code

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ahmed-e-abdulaziz/glsync/config"
	"github.com/stretchr/testify/assert"
)

//go:embed leetcode-testdata/leetcode-responses/question-submission-list-response.json
var questionSubmissionListResponse []byte

//go:embed leetcode-testdata/leetcode-responses/submission-details-response.json
var submissionDetailsResponse []byte

//go:embed leetcode-testdata/leetcode-responses/user-progress-question-list-response.json
var userProgressQuestionListResponse []byte

var (
	submissionListCalled           = false
	submissionDetailsCalled        = false
	userProgressQuestionListCalled = false
)

var (
	lc             leetcode
	currentHandler func(w http.ResponseWriter, reqBody string)
	sleeps         []time.Duration // waits requested by the client, recorded instead of slept
)

func TestMain(m *testing.M) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqBody, _ := io.ReadAll(r.Body)
		currentHandler(w, string(reqBody))
	}))
	testUrl := "http://" + server.Listener.Addr().String()
	cfg := config.Config{LcCookie: "COOKIE", RepoUrl: "REPO_URL"}
	lc = NewLeetCode(cfg, testUrl)
	lc.sleep = func(d time.Duration) { sleeps = append(sleeps, d) }
	m.Run()
}

func TestFetchSubmissions(t *testing.T) {
	// Given
	currentHandler = func(w http.ResponseWriter, reqBody string) {
		if strings.Contains(reqBody, "userProgressQuestionList") {
			userProgressQuestionListCalled = true
			_, err := w.Write(userProgressQuestionListResponse)
			if err != nil {
				t.Fatal("Couldn't write userProgressQuestionListResponse to response correctly")
			}
		}
		if strings.Contains(reqBody, "submissionList") {
			submissionListCalled = true
			_, err := w.Write(questionSubmissionListResponse)
			if err != nil {
				t.Fatal("Couldn't write questionSubmissionListResponse to response correctly")
			}
		}
		if strings.Contains(reqBody, "submissionDetails") {
			submissionDetailsCalled = true
			_, err := w.Write(submissionDetailsResponse)
			if err != nil {
				t.Fatal("Couldn't write submissionDetailsResponse to response correctly")
			}
		}
	}

	// When
	res, _ := lc.FetchSubmissions()
	submission := res[0]

	// Then
	assert.Equal(t, submission.Id, "128")
	assert.Equal(t, submission.Lang, "golang")
	assert.Equal(t, submission.Title, "Longest Consecutive Sequence")
	assert.True(t, userProgressQuestionListCalled)
	assert.True(t, submissionListCalled)
	assert.True(t, submissionDetailsCalled)
}

func TestFetchSubmissionsShouldReturnErrorWhenFetchQuestionsFails(t *testing.T) {
	// Given
	currentHandler = func(w http.ResponseWriter, reqBody string) {
		if strings.Contains(reqBody, "userProgressQuestionList") {
			panic("panicing so the method fetchSubmissionCode fails")
		}
	}

	// When
	_, err := lc.FetchSubmissions()

	// Then
	assert.Error(t, err)
}

func TestFetchSubmissionsShouldReturnErrorWhenFetchSubmissionOverviewFails(t *testing.T) {
	// Given
	currentHandler = func(w http.ResponseWriter, reqBody string) {
		if strings.Contains(reqBody, "userProgressQuestionList") {
			_, err := w.Write(userProgressQuestionListResponse)
			if err != nil {
				t.Error(err)
			}
		}
		if strings.Contains(reqBody, "submissionList") {
			panic("panicing so the method fetchSubmissionCode fails")
		}
	}

	// When
	_, err := lc.FetchSubmissions()

	// Then
	assert.Error(t, err)
}

func TestFetchSubmissionsShouldReturnErrorWhenFetchSubmissionCodeFails(t *testing.T) {
	// Given
	currentHandler = func(w http.ResponseWriter, reqBody string) {
		if strings.Contains(reqBody, "userProgressQuestionList") {
			_, err := w.Write(userProgressQuestionListResponse)
			if err != nil {
				t.Error(err)
			}
		}
		if strings.Contains(reqBody, "submissionList") {
			_, err := w.Write(questionSubmissionListResponse)
			if err != nil {
				t.Error(err)
			}
		}
		if strings.Contains(reqBody, "submissionDetails") {
			panic("panicing so the method fetchSubmissionCode fails")
		}
	}

	// When
	_, err := lc.FetchSubmissions()

	// Then
	assert.Error(t, err)
}

func TestFetchSubmissionsShouldRetryAndFailWithEmptySubmissionDataDetails(t *testing.T) {
	// Given
	attemptCount := 0
	currentHandler = func(w http.ResponseWriter, reqBody string) {
		if strings.Contains(reqBody, "submissionDetails") {
			response := RequestBody[lcSubmissionDetailsData]{
				Data: lcSubmissionDetailsData{
					Details: nil,
				},
			}
			json.NewEncoder(w).Encode(response)
			attemptCount++
		}
	}

	// When
	code, err := lc.fetchSubmissionCode("123")

	// Then
	assert.Error(t, err)
	assert.Empty(t, code)
	assert.Equal(t, lc.retry.maxAttempts, attemptCount)
}

func TestFetchSubmissionsShouldRetryAndSucceedWithValidCode(t *testing.T) {
	// Given
	attemptCount := 0
	currentHandler = func(w http.ResponseWriter, reqBody string) {
		if strings.Contains(reqBody, "submissionDetails") {
			attemptCount++
			response := RequestBody[lcSubmissionDetailsData]{
				Data: lcSubmissionDetailsData{
					Details: &lcSubmissionDetails{
						Code: "",
					},
				},
			}
			if attemptCount > 3 {
				response.Data.Details.Code = "valid code"
			}
			json.NewEncoder(w).Encode(response)
		}
	}

	// When
	code, err := lc.fetchSubmissionCode("123")

	// Then
	assert.NoError(t, err)
	assert.Equal(t, "valid code", code)
	assert.Equal(t, 4, attemptCount)
}

func TestFetchSubmissionsShouldRetryAndFailWithEmptyCode(t *testing.T) {
	// Given
	attemptCount := 0
	currentHandler = func(w http.ResponseWriter, reqBody string) {
		if strings.Contains(reqBody, "submissionDetails") {
			response := RequestBody[lcSubmissionDetailsData]{
				Data: lcSubmissionDetailsData{
					Details: &lcSubmissionDetails{
						Code: "",
					},
				},
			}
			json.NewEncoder(w).Encode(response)
			attemptCount++
		}
	}

	// When
	code, err := lc.fetchSubmissionCode("123")

	// Then
	assert.Error(t, err)
	assert.Empty(t, code)
	assert.Equal(t, lc.retry.maxAttempts, attemptCount)
}

func TestFetchSubmissionsShouldUseAcceptedSubmissionTimestamp(t *testing.T) {
	// Given the question was last attempted later than the accepted submission was made
	acceptedAt := time.Date(2023, 1, 2, 3, 4, 5, 0, time.UTC)
	listResponse := strings.Replace(string(questionSubmissionListResponse),
		`"timestamp": "1735406731"`, fmt.Sprintf(`"timestamp": "%d"`, acceptedAt.Unix()), 1)
	currentHandler = func(w http.ResponseWriter, reqBody string) {
		switch {
		case strings.Contains(reqBody, "userProgressQuestionList"):
			w.Write(userProgressQuestionListResponse)
		case strings.Contains(reqBody, "submissionList"):
			w.Write([]byte(listResponse))
		case strings.Contains(reqBody, "submissionDetails"):
			w.Write(submissionDetailsResponse)
		}
	}

	// When
	res, err := lc.FetchSubmissions()

	// Then the commit date is the accepted submission's time, not lastSubmittedAt
	assert.NoError(t, err)
	assert.Equal(t, acceptedAt, res[0].LastSubmittedAt)
}

func TestSubmittedAtFallsBackWhenTimestampMissing(t *testing.T) {
	fallback := time.Date(2024, 12, 28, 17, 25, 31, 0, time.UTC)
	assert.Equal(t, fallback, lcSumbissionOverview{}.submittedAt(fallback))
	assert.Equal(t, fallback, lcSumbissionOverview{Timestamp: "garbage"}.submittedAt(fallback))
}

func TestRetryHonorsRetryAfterOnHTTP429(t *testing.T) {
	sleeps = nil
	attempts := 0
	currentHandler = func(w http.ResponseWriter, reqBody string) {
		attempts++
		if attempts == 1 {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(`{"data":{"submissionDetails":{"code":"ok"}}}`))
	}

	code, err := lc.fetchSubmissionCode("123")

	assert.NoError(t, err)
	assert.Equal(t, "ok", code)
	assert.Equal(t, []time.Duration{7 * time.Second}, sleeps)
}

func TestRetryDoublesRateLimitWaitWithoutRetryAfter(t *testing.T) {
	sleeps = nil
	attempts := 0
	currentHandler = func(w http.ResponseWriter, reqBody string) {
		attempts++
		if attempts <= 2 {
			// leetcode.cn's rate-limit message, served with HTTP 200
			w.Write([]byte(`{"errors":[{"message":"` + cnRateLimitMessage + `"}]}`))
			return
		}
		w.Write([]byte(`{"data":{"submissionDetails":{"code":"ok"}}}`))
	}

	_, err := lc.fetchSubmissionCode("123")

	assert.NoError(t, err)
	assert.Equal(t, []time.Duration{30 * time.Second, 60 * time.Second}, sleeps)
}

func TestRetryBacksOffExponentiallyOnServerErrors(t *testing.T) {
	sleeps = nil
	attempts := 0
	currentHandler = func(w http.ResponseWriter, reqBody string) {
		attempts++
		w.WriteHeader(http.StatusBadGateway)
	}

	_, err := lc.fetchSubmissionCode("123")

	assert.Error(t, err)
	assert.Equal(t, lc.retry.maxAttempts, attempts)
	assert.Equal(t, []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second,
		30 * time.Second, 30 * time.Second, 30 * time.Second}, sleeps)
}

func TestRetryStopsImmediatelyOnAccessDenied(t *testing.T) {
	sleeps = nil
	attempts := 0
	currentHandler = func(w http.ResponseWriter, reqBody string) {
		attempts++
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte("<html>Just a moment...</html>"))
	}

	_, err := lc.FetchSubmissions()

	assert.Error(t, err)
	assert.True(t, isAuthFailure(err))
	assert.Equal(t, 1, attempts)
	assert.Empty(t, sleeps)
}

func TestFetchSubmissionsAbortsOnAccessDeniedMidRun(t *testing.T) {
	sleeps = nil
	detailCalls := 0
	currentHandler = func(w http.ResponseWriter, reqBody string) {
		switch {
		case strings.Contains(reqBody, "userProgressQuestionList"):
			w.Write(userProgressQuestionListResponse)
		case strings.Contains(reqBody, "submissionList"):
			w.Write(questionSubmissionListResponse)
		case strings.Contains(reqBody, "submissionDetails"):
			detailCalls++
			w.WriteHeader(http.StatusForbidden)
		}
	}

	_, err := lc.FetchSubmissions()

	assert.True(t, isAuthFailure(err))
	assert.Equal(t, 1, detailCalls)
}

func TestRetryWaitsAfterTimeout(t *testing.T) {
	sleeps = nil
	attempts := 0
	currentHandler = func(w http.ResponseWriter, reqBody string) {
		attempts++
		if attempts == 1 {
			time.Sleep(200 * time.Millisecond) // longer than the client timeout below
		}
		w.Write([]byte(`{"data":{"submissionDetails":{"code":"ok"}}}`))
	}
	fastTimeout := lc
	fastTimeout.client = &http.Client{Timeout: 50 * time.Millisecond}

	code, err := fastTimeout.fetchSubmissionCode("123")

	assert.NoError(t, err)
	assert.Equal(t, "ok", code)
	assert.Equal(t, []time.Duration{30 * time.Second}, sleeps)
}

func TestParseRetryAfter(t *testing.T) {
	assert.Equal(t, 120*time.Second, parseRetryAfter("120"))
	assert.Equal(t, time.Duration(0), parseRetryAfter(""))
	assert.Equal(t, time.Duration(0), parseRetryAfter("soon"))
	inAMinute := time.Now().Add(time.Minute).UTC().Format(http.TimeFormat)
	assert.InDelta(t, float64(time.Minute), float64(parseRetryAfter(inAMinute)), float64(2*time.Second))
}

func TestRetryCapsHugeRetryAfter(t *testing.T) {
	p := defaultRetryPolicy(false)
	assert.Equal(t, maxRetryAfter, p.waitFor(&requestError{kind: failRateLimited, retryAfter: 5 * time.Hour}, 1, 0))
}

func TestCNRateLimitWaitsLongerThanCom(t *testing.T) {
	p := defaultRetryPolicy(true)
	assert.Equal(t, 520*time.Second, p.waitFor(&requestError{kind: failRateLimited}, 1, 0))
	assert.Equal(t, 520*time.Second, p.waitFor(&requestError{kind: failRateLimited}, 2, 1))
}
