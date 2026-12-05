package code

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"time"
)

// requestTimeout bounds a single HTTP request to LeetCode, so a stalled
// connection can't hang a long sync forever.
const requestTimeout = 30 * time.Second

// maxRetryAfter caps a server-provided Retry-After so a bogus value can't park
// the tool for hours.
const maxRetryAfter = 10 * time.Minute

// failureKind decides whether and how long to wait before retrying a request.
type failureKind int

const (
	// failTransient covers network errors, 5xx responses and LeetCode returning
	// null or empty data (which it does a lot). Retried with exponential backoff.
	failTransient failureKind = iota
	// failTimeout means the request timed out, which is often throttling in
	// disguise. Retried after retryPolicy.timeoutWait.
	failTimeout
	// failRateLimited is an explicit rate limit (HTTP 429 or leetcode.cn's
	// message). Retried after Retry-After, or retryPolicy.rateLimitWait doubling.
	failRateLimited
	// failFatal won't be fixed by waiting (bad response, missing data). Not retried.
	failFatal
	// failAuth means LeetCode or Cloudflare rejected the credentials. Not retried,
	// and aborts the whole sync since every other request would fail the same way.
	failAuth
)

type requestError struct {
	kind       failureKind
	retryAfter time.Duration
	err        error
}

func (e *requestError) Error() string { return e.err.Error() }
func (e *requestError) Unwrap() error { return e.err }

func failure(kind failureKind, format string, args ...any) error {
	return &requestError{kind: kind, err: fmt.Errorf(format, args...)}
}

// ErrAccessDenied is wrapped by errors returned when LeetCode or Cloudflare
// rejects the credentials.
var ErrAccessDenied = errors.New("access denied")

// IsAccessDenied reports whether err means LeetCode rejected the credentials.
// Every other request would fail the same way, so callers should stop.
func IsAccessDenied(err error) bool {
	return errors.Is(err, ErrAccessDenied)
}

type retryPolicy struct {
	maxAttempts      int           // total attempts, including the first one
	backoff          time.Duration // first wait after a transient failure, doubles each attempt
	maxBackoff       time.Duration
	timeoutWait      time.Duration // wait after a timeout
	rateLimitWait    time.Duration // first wait after a rate limit without Retry-After, doubles each time
	maxRateLimitWait time.Duration
}

func defaultRetryPolicy(cn bool) retryPolicy {
	p := retryPolicy{
		maxAttempts:      8,
		backoff:          2 * time.Second,
		maxBackoff:       30 * time.Second,
		timeoutWait:      30 * time.Second,
		rateLimitWait:    30 * time.Second,
		maxRateLimitWait: 5 * time.Minute,
	}
	if cn {
		// leetcode.cn's submission detail limit is ~60 requests per 10-minute
		// sliding window; empirically it clears ~510s after being hit.
		p.rateLimitWait = 520 * time.Second
		p.maxRateLimitWait = 520 * time.Second
	}
	return p
}

func (p retryPolicy) waitFor(e *requestError, attempt, rateLimitsSeen int) time.Duration {
	switch e.kind {
	case failRateLimited:
		if e.retryAfter > 0 {
			return min(e.retryAfter, maxRetryAfter)
		}
		return doubled(p.rateLimitWait, rateLimitsSeen, p.maxRateLimitWait)
	case failTimeout:
		return p.timeoutWait
	default:
		return doubled(p.backoff, attempt-1, p.maxBackoff)
	}
}

func doubled(base time.Duration, times int, limit time.Duration) time.Duration {
	d := base
	for i := 0; i < times && d < limit; i++ {
		d *= 2
	}
	return min(d, limit)
}

// withRetry runs fn until it succeeds, fails with a non-retryable error, or
// runs out of attempts. Errors that aren't a *requestError are treated as transient.
func withRetry[T any](lc leetcode, op string, fn func() (T, error)) (T, error) {
	var zero T
	rateLimitsSeen := 0
	for attempt := 1; ; attempt++ {
		res, err := fn()
		if err == nil {
			return res, nil
		}
		reqErr := &requestError{kind: failTransient, err: err}
		errors.As(err, &reqErr)
		if reqErr.kind == failFatal || reqErr.kind == failAuth {
			return zero, err
		}
		if attempt >= lc.retry.maxAttempts {
			return zero, fmt.Errorf("%s: giving up after %d attempts: %w", op, attempt, err)
		}
		wait := lc.retry.waitFor(reqErr, attempt, rateLimitsSeen)
		if reqErr.kind == failRateLimited {
			rateLimitsSeen++
		}
		log.Printf("\t%s failed: %v. Retry %d/%d in %v\n", op, err, attempt, lc.retry.maxAttempts-1, wait)
		lc.sleep(wait)
	}
}

func isTimeout(err error) bool {
	var netErr net.Error
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout())
}

// parseRetryAfter reads a Retry-After header given in seconds or as an HTTP date.
func parseRetryAfter(value string) time.Duration {
	if value == "" {
		return 0
	}
	if secs, err := strconv.Atoi(value); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(time.Until(at), 0)
	}
	return 0
}
