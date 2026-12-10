package storage

import (
	"context"
	"sync"
	"time"
)

type ReadStatement struct {
	SQL      string
	Duration time.Duration
	Err      error
}

type ReadStatements struct {
	mu   sync.Mutex
	list []ReadStatement
}

type readStatementsKey struct{}

func WithReadStatements(ctx context.Context) (context.Context, *ReadStatements) {
	statements := &ReadStatements{}
	return context.WithValue(ctx, readStatementsKey{}, statements), statements
}

func (s *ReadStatements) List() []ReadStatement {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ReadStatement(nil), s.list...)
}

func recordStatement(ctx context.Context, query string, began time.Time, err error) {
	statements, _ := ctx.Value(readStatementsKey{}).(*ReadStatements)
	if statements == nil {
		return
	}
	statements.mu.Lock()
	defer statements.mu.Unlock()
	statements.list = append(statements.list, ReadStatement{SQL: query, Duration: time.Since(began), Err: err})
}
