package code

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ahmed-e-abdulaziz/glsync/config"
)

//go:embed leetcode-graphql/submission-details-query.json
var submissionDetailsQuery string

//go:embed leetcode-graphql/submission-list-query.json
var submissionListQuery string

//go:embed leetcode-graphql/submission-list-cn-query.json
var submissionListQueryCN string

//go:embed leetcode-graphql/submission-detail-cn-query.json
var submissionDetailQueryCN string

//go:embed leetcode-graphql/user-progress-question-list-query.json
var userProgressQuestionListQuery string

// cnRequestDelay throttles submission detail fetches on leetcode.cn.
// Measured: 10-minute sliding window, quota of 60 requests (1 req/10s).
// Each HTTP round-trip takes ~1s, so a 9s sleep gives ~10s total cycle,
// staying at the safe boundary without wasting extra time.
// Total run time: ~560 * 10s = ~95 minutes for 560 questions.
const cnRequestDelay = 9 * time.Second

// Implementation of CodeClient for LeetCode
type leetcode struct {
	cfg          config.Config
	graphqlUrl   string
	cookieDomain string // e.g. ".leetcode.com" or ".leetcode.cn"
	siteOrigin   string // e.g. "https://leetcode.com" or "https://leetcode.cn"
	client       *http.Client
	retry        retryPolicy
	sleep        func(time.Duration) // replaced in tests so retries don't actually wait
}

func NewLeetCode(cfg config.Config, leetcodeGraphqlUrl string) leetcode {
	lc := leetcode{
		cfg:          cfg,
		graphqlUrl:   leetcodeGraphqlUrl,
		cookieDomain: ".leetcode.com",
		siteOrigin:   "https://leetcode.com",
		client:       &http.Client{Timeout: requestTimeout},
		sleep:        time.Sleep,
	}
	if strings.Contains(leetcodeGraphqlUrl, "leetcode.cn") {
		lc.cookieDomain = ".leetcode.cn"
		lc.siteOrigin = "https://leetcode.cn"
	}
	lc.retry = defaultRetryPolicy(lc.isCN())
	return lc
}

func (lc leetcode) isCN() bool {
	return lc.cookieDomain == ".leetcode.cn"
}

// FetchQuestions returns every question the user has solved.
//
// Requires cfg.LcCookie to be set correctly or will fail due to access errors.
func (lc leetcode) FetchQuestions() ([]Question, error) {
	lcQuestions, err := lc.fetchQuestions()
	if err != nil {
		return nil, fmt.Errorf("failed to fetch questions from LeetCode: %w", err)
	}
	questions := make([]Question, len(lcQuestions))
	for i, q := range lcQuestions {
		questions[i] = Question{q.FrontendId, q.Title, q.TitleSlug, q.LastSubmittedAt}
	}
	return questions, nil
}

// FetchLatestAcceptedSubmission returns the question's latest accepted
// submission, without its code.
func (lc leetcode) FetchLatestAcceptedSubmission(q Question) (Submission, error) {
	overview, err := lc.fetchSubmissionOverview(q.TitleSlug)
	if err != nil {
		return Submission{}, err
	}
	return Submission{
		Id:           q.Id,
		Title:        q.Title,
		TitleSlug:    q.TitleSlug,
		SubmissionId: overview.Id,
		SubmittedAt:  overview.submittedAt(q.LastSubmittedAt),
		Lang:         overview.Lang,
	}, nil
}

// FetchSubmissionCode returns the code of s.
func (lc leetcode) FetchSubmissionCode(s Submission) (string, error) {
	// Throttle requests on CN to avoid triggering the rate limiter.
	if lc.isCN() {
		lc.sleep(cnRequestDelay)
	}
	return lc.fetchSubmissionCode(s.SubmissionId)
}

// Fetches question to extract required info for Submission struct
// Uses LC's GraphQl query that's called userProgressQuestionList
func (lc leetcode) fetchQuestions() ([]lcQuestion, error) {
	return withRetry(lc, "fetching solved questions", func() ([]lcQuestion, error) {
		data, err := queryAs[lcUserProgressQuestionListData](lc, userProgressQuestionListQuery)
		return data.QuestionsList.Questions, err
	})
}

// Fetches id and language of the latest accepted submission of a question.
// Uses LC's GraphQl query that's called submissionList
//
// titleSlug is a no-whitespace representation of the question title, used to query submissions for a question
func (lc leetcode) fetchSubmissionOverview(titleSlug string) (lcSumbissionOverview, error) {
	submissions, err := withRetry(lc, "fetching submissions of "+titleSlug, func() ([]lcSumbissionOverview, error) {
		if lc.isCN() {
			// leetcode.cn uses "submissionList" field; leetcode.com uses "questionSubmissionList"
			data, err := queryAs[lcSubmissionListDataCN](lc, fmt.Sprintf(submissionListQueryCN, titleSlug))
			return data.LCSubmissionList.LCSubmissions, err
		}
		data, err := queryAs[lcSubmissionListData](lc, fmt.Sprintf(submissionListQuery, titleSlug))
		return data.LCSubmissionList.LCSubmissions, err
	})
	if err != nil {
		return lcSumbissionOverview{}, err
	}
	if len(submissions) == 0 {
		return lcSumbissionOverview{}, fmt.Errorf("no submissions found for question: %s", titleSlug)
	}
	return submissions[0], nil // we only need the latest accepted submission
}

// Fetches submission's code using the leetcode's submission id.
// On leetcode.cn uses submissionDetail (singular); on leetcode.com uses submissionDetails (plural).
func (lc leetcode) fetchSubmissionCode(id string) (string, error) {
	return withRetry(lc, "fetching code of submission "+id, func() (string, error) {
		var details *lcSubmissionDetails
		if lc.isCN() {
			data, err := queryAs[lcSubmissionDetailDataCN](lc, fmt.Sprintf(submissionDetailQueryCN, id))
			if err != nil {
				return "", err
			}
			details = data.Detail
		} else {
			data, err := queryAs[lcSubmissionDetailsData](lc, fmt.Sprintf(submissionDetailsQuery, id))
			if err != nil {
				return "", err
			}
			details = data.Details
		}
		// LeetCode frequently returns null or empty details for valid submissions; retrying usually fixes it.
		if details == nil {
			return "", failure(failTransient, "LeetCode returned no details for submission %s", id)
		}
		if details.Code == "" {
			return "", failure(failTransient, "LeetCode returned empty code for submission %s", id)
		}
		return details.Code, nil
	})
}

// queryAs sends query and decodes the response's "data" field into T.
func queryAs[T any](lc leetcode, query string) (T, error) {
	var body RequestBody[T]
	bodyBytes, err := lc.queryLeetcode(query)
	if err != nil {
		return body.Data, err
	}
	if err := json.Unmarshal(bodyBytes, &body); err != nil {
		return body.Data, failure(failFatal, "error parsing response from LeetCode: %w", err)
	}
	return body.Data, nil
}

// leetcode.cn rate-limits with a JSON-escaped Chinese message. The raw response
// body contains literal \uXXXX sequences, not decoded UTF-8, so we match the
// escaped form. "超出访问限制" = 超出访问限制
const cnRateLimitMessage = `超出访问限制`

// queryLeetcode sends the query string to leetcode's GraphQL URL once.
//
// On success it returns the response body. Failures are returned as a
// *requestError whose kind tells withRetry whether and how long to wait.
func (lc leetcode) queryLeetcode(query string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodPost, lc.graphqlUrl, bytes.NewBufferString(query))
	if err != nil {
		return nil, failure(failFatal, "building request: %w", err)
	}
	lc.addCookieAndHeaders(req)
	res, err := lc.client.Do(req)
	if err != nil {
		if isTimeout(err) {
			return nil, failure(failTimeout, "request timed out: %w", err)
		}
		return nil, failure(failTransient, "request failed: %w", err)
	}
	defer res.Body.Close()
	bodyBytes, err := io.ReadAll(res.Body)
	if err != nil {
		if isTimeout(err) {
			return nil, failure(failTimeout, "timed out reading response: %w", err)
		}
		return nil, failure(failTransient, "reading response: %w", err)
	}

	switch {
	case res.StatusCode == http.StatusTooManyRequests || bytes.Contains(bodyBytes, []byte(cnRateLimitMessage)):
		return nil, &requestError{
			kind:       failRateLimited,
			retryAfter: parseRetryAfter(res.Header.Get("Retry-After")),
			err:        fmt.Errorf("rate limited by LeetCode (HTTP %d)", res.StatusCode),
		}
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return nil, failure(failAuth, "%w (HTTP %d) by %s, your cookies are probably expired or invalid"+
			" (on leetcode.cn, copy a fresh cf_clearance): %s", ErrAccessDenied, res.StatusCode, lc.graphqlUrl, preview(bodyBytes))
	case res.StatusCode >= 500:
		return nil, failure(failTransient, "server error (HTTP %d) from %s: %s", res.StatusCode, lc.graphqlUrl, preview(bodyBytes))
	case res.StatusCode >= 300:
		return nil, failure(failFatal, "unexpected HTTP %d from %s: %s", res.StatusCode, lc.graphqlUrl, preview(bodyBytes))
	case len(bodyBytes) > 0 && bodyBytes[0] != '{' && bodyBytes[0] != '[':
		// A non-JSON response (e.g. HTML error page) would cause confusing downstream
		// JSON parse errors; surface the HTTP status and a snippet here instead.
		return nil, failure(failTransient, "unexpected non-JSON response (HTTP %d) from %s: %s",
			res.StatusCode, lc.graphqlUrl, preview(bodyBytes))
	}
	return bodyBytes, nil
}

func preview(body []byte) string {
	if len(body) > 300 {
		return string(body[:300]) + "..."
	}
	return string(body)
}

// browserUserAgent is a standard Chrome UA sent with every request.
// Cloudflare and leetcode.cn both fingerprint the User-Agent; the Go default
// ("Go-http-client/2.0") is immediately flagged as a bot.
const browserUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) " +
	"AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// Adds cfg.LcCookie cookie and necessary headers to req.
// For leetcode.cn, also attaches the csrftoken and cf_clearance cookies,
// x-csrftoken header, and the Referer/Origin headers required by Django's
// CSRF middleware and Cloudflare Bot Management.
func (lc leetcode) addCookieAndHeaders(req *http.Request) {
	req.AddCookie(&http.Cookie{
		Name:     "LEETCODE_SESSION",
		Value:    lc.cfg.LcCookie,
		Path:     "/",
		Domain:   lc.cookieDomain,
		HttpOnly: true,
		MaxAge:   1209600,
		SameSite: http.SameSiteLaxMode,
		Secure:   true,
	})
	if lc.cfg.LcCsrfToken != "" {
		req.AddCookie(&http.Cookie{
			Name:     "csrftoken",
			Value:    lc.cfg.LcCsrfToken,
			Path:     "/",
			Domain:   lc.cookieDomain,
			SameSite: http.SameSiteLaxMode,
			Secure:   true,
		})
		req.Header.Add("x-csrftoken", lc.cfg.LcCsrfToken)
	}
	if lc.cfg.LcCfClearance != "" {
		// Cloudflare sets cf_clearance after the browser solves its JS challenge.
		// It is bound to the IP + User-Agent that solved the challenge, so
		// browserUserAgent must match what your browser sent at that time.
		req.AddCookie(&http.Cookie{
			Name:   "cf_clearance",
			Value:  lc.cfg.LcCfClearance,
			Path:   "/",
			Domain: lc.cookieDomain,
			Secure: true,
		})
	}
	req.Header.Set("User-Agent", browserUserAgent)
	req.Header.Add("Authorization", fmt.Sprintf("Bearer %v", lc.cfg.LcCookie))
	req.Header.Add("Connection", "keep-alive")
	req.Header.Add("Content-type", "application/json")
	// Django's CsrfViewMiddleware validates Referer against Origin for HTTPS
	// requests; without it the server returns a 403 HTML page instead of JSON.
	req.Header.Add("Referer", lc.siteOrigin+"/")
	req.Header.Add("Origin", lc.siteOrigin)
}

type RequestBody[T any] struct {
	Data T `json:"data"`
}

type lcUserProgressQuestionListData struct {
	QuestionsList lcUserProgressQuestionList `json:"userProgressQuestionList"`
}

type lcUserProgressQuestionList struct {
	Questions []lcQuestion `json:"questions"`
}

type lcQuestion struct {
	FrontendId      string    `json:"frontendId"`
	Title           string    `json:"title"`
	TitleSlug       string    `json:"titleSlug"`
	LastSubmittedAt time.Time `json:"lastSubmittedAt"`
	QuestionStatus  string    `json:"questionStatus"`
	LastResult      string    `json:"lastResult"`
}

type lcSubmissionListData struct {
	LCSubmissionList lcSubmissionList `json:"questionSubmissionList"`
}

// lcSubmissionListDataCN is used for leetcode.cn whose GraphQL schema exposes
// the field as "submissionList" instead of "questionSubmissionList".
type lcSubmissionListDataCN struct {
	LCSubmissionList lcSubmissionList `json:"submissionList"`
}

type lcSubmissionList struct {
	LCSubmissions []lcSumbissionOverview `json:"submissions"`
}

type lcSumbissionOverview struct {
	Id        string `json:"id"`
	Lang      string `json:"lang"`
	Timestamp string `json:"timestamp"` // unix seconds as a string; not requested by the leetcode.cn query
}

// submittedAt returns when this submission was made. The question's
// lastSubmittedAt is the time of the user's latest attempt of any status, so it
// is only used as a fallback when the submission has no timestamp (leetcode.cn).
func (s lcSumbissionOverview) submittedAt(fallback time.Time) time.Time {
	secs, err := strconv.ParseInt(s.Timestamp, 10, 64)
	if err != nil || secs <= 0 {
		return fallback
	}
	return time.Unix(secs, 0).UTC()
}

type lcSubmissionDetailsData struct {
	Details *lcSubmissionDetails `json:"submissionDetails"`
}

type lcSubmissionDetails struct {
	Code string `json:"code"`
}

// lcSubmissionDetailDataCN is the response wrapper for leetcode.cn's
// submissionDetail (singular) GraphQL field.
type lcSubmissionDetailDataCN struct {
	Detail *lcSubmissionDetails `json:"submissionDetail"`
}
