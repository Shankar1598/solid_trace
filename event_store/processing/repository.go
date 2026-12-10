package processing

import "github.com/solidtrace/event_store/models"

type IssueRepository interface {
	FindIssueByFingerprint(projectID uint32, fingerprint string) (issueID int64, fingerprintID int64, issueStatus int, found bool, err error)

	FindOrCreateIssue(projectID uint32, fingerprint, title, culprit, kind string) (issueID int64, fingerprintID int64, issueStatus int, created bool, err error)

	ReopenIssue(issueID int64) error

	RecordSeenEvents(projectID uint32, events []models.Event, throughUUID string) error
}

const (
	IssueStatusOpen     = 0
	IssueStatusResolved = 1
)
