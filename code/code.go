// This package is responsible for fetching the submissions of any code challenges site
// It is currently implemented by [leetcode.go]
package code

import "time"

// CodeClient fetches a user's solved questions and their accepted submissions.
// The work is split into three calls so the caller can decide which questions
// need fetching, order them, and commit as it goes.
type CodeClient interface {
	// FetchQuestions returns every question the user has solved.
	FetchQuestions() ([]Question, error)
	// FetchLatestAcceptedSubmission returns the question's latest accepted
	// submission, without its code.
	FetchLatestAcceptedSubmission(q Question) (Submission, error)
	// FetchSubmissionCode returns the code of a submission returned by
	// FetchLatestAcceptedSubmission.
	FetchSubmissionCode(s Submission) (string, error)
}

type Question struct {
	Id              string
	Title           string
	TitleSlug       string
	LastSubmittedAt time.Time // the user's latest attempt of any status
}

type Submission struct {
	Id           string // the question's id
	Title        string
	TitleSlug    string
	SubmissionId string
	SubmittedAt  time.Time
	Lang         string
	Code         string
}
