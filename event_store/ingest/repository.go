package ingest

import (
	"time"

	"github.com/solidtrace/event_store/models"
)

type EventWriter interface {
	WriteEvent(event *models.Event) error
}

type LogWriter interface {
	WriteLogBatch(projectID uint32, logs []models.Log, receivedAt time.Time) error
}

type TransactionWriter interface {
	WriteTransactionBatch(projectID uint32, transactions []models.Transaction, receivedAt time.Time) error
}

type Retention interface {
	LogRetentionDays(projectID uint32) (int, error)
}

type FixedRetention int

func (days FixedRetention) LogRetentionDays(uint32) (int, error) {
	return int(days), nil
}
