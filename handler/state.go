package handler

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"time"
)

// stateFile records, inside the target repo, what has already been synced, so
// later runs only fetch questions that changed. Living in the repo means it is
// pushed along with the commits it describes and works from any machine.
const stateFile = ".glsync.json"

const stateVersion = 1

const stateCommitMessage = "Update glsync sync state"

type syncState struct {
	Version   int                       `json:"version"`
	Questions map[string]syncedQuestion `json:"questions"` // keyed by title slug
}

type syncedQuestion struct {
	SubmissionId string    `json:"submissionId"`
	SubmittedAt  time.Time `json:"submittedAt"`
	// LastSubmittedAt is the question's latest attempt (of any status) when it
	// was last checked. A question that hasn't been attempted since is skipped
	// without any requests to LeetCode.
	LastSubmittedAt time.Time `json:"lastSubmittedAt"`
}

func newSyncState() *syncState {
	return &syncState{Version: stateVersion, Questions: map[string]syncedQuestion{}}
}

// parseSyncState reads the state file's content. Unreadable or unknown state is
// discarded with a warning: the cost is one full sync, not a failed run.
func parseSyncState(data []byte, readErr error) *syncState {
	if errors.Is(readErr, fs.ErrNotExist) {
		log.Printf("No %s found in the repo, syncing every question\n", stateFile)
		return newSyncState()
	}
	if readErr != nil {
		log.Printf("Warning: couldn't read %s, syncing every question: %v\n", stateFile, readErr)
		return newSyncState()
	}
	s := newSyncState()
	if err := json.Unmarshal(data, s); err != nil || s.Version != stateVersion || s.Questions == nil {
		log.Printf("Warning: ignoring unreadable or unsupported %s, syncing every question\n", stateFile)
		return newSyncState()
	}
	return s
}

func (s *syncState) marshal() string {
	data, _ := json.MarshalIndent(s, "", "  ") // map keys are sorted, so diffs stay small
	return string(data) + "\n"
}

// latestSubmittedAt is used to date the state commit, so bookkeeping doesn't
// add a contribution on the day the tool happens to run.
func (s *syncState) latestSubmittedAt() time.Time {
	var latest time.Time
	for _, q := range s.Questions {
		if q.SubmittedAt.After(latest) {
			latest = q.SubmittedAt
		}
	}
	if latest.IsZero() {
		return time.Now()
	}
	return latest
}
