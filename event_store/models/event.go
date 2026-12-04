package models

import "time"

type Event struct {
	ProjectID          uint32            `json:"project_id"`
	EventUUID          string            `json:"uuid"`
	Timestamp          time.Time         `json:"timestamp"`
	RawJSON            []byte            `json:"-"`
	Tags               map[string]string `json:"tags"`
	Environment        string            `json:"environment"`
	ServerName         string            `json:"server_name"`
	Release            string            `json:"release"`
	Level              string            `json:"level"`
	TraceID            string            `json:"trace_id"`
	IssueFingerprintID int64             `json:"issue_fingerprint_id"`
	IssueID            int64             `json:"issue_id"`
	IsNewIssue         bool              `json:"is_new_issue"`
}
