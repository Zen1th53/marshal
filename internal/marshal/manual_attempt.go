package marshal

import "time"

const ManualReviewQueued = "queued for a review slot"

type ManualAttempt struct {
	RequestID string    `json:"requestId"`
	RunID     string    `json:"runId"`
	TaskID    string    `json:"taskId"`
	Stage     string    `json:"stage"`
	Phase     string    `json:"phase"`
	Started   time.Time `json:"started"`
	Deadline  time.Time `json:"deadline"`
	Finished  time.Time `json:"finished"`
	Outcome   string    `json:"outcome,omitempty"`
}
