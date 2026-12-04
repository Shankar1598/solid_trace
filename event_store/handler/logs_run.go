package handler

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

const maxTimeoutSeconds = 24 * 60 * 60

// Fiber gives a handler no context that ends when the client goes away.
type run struct {
	ctx        context.Context
	cancel     context.CancelFunc
	began      time.Time
	timeout    float64
	read       string
	projectID  string
	requestID  string
	userEmail  string
	userName   string
	statements *storage.ReadStatements
	estimate   ReadEstimate
	release    func()
}

var readKinds = map[string]string{"query": storage.ReadNewestPage, "match": storage.ReadMatch, "histogram": storage.ReadHistogram}

func startRun(c *fiber.Ctx, read string, timeoutSeconds *float64) (*run, fiber.Map) {
	// Fiber reuses a request's buffers once its handler returns.
	r := &run{began: time.Now(), read: read, projectID: strings.Clone(c.Params("project_id")), requestID: strings.Clone(c.Get("X-Request-Id"))}
	ctx := c.UserContext()
	if kind, ok := readKinds[read]; ok {
		if projectID, err := parseProjectID(c); err == nil {
			ctx = storage.TagRead(ctx, projectID, kind)
		}
	}
	if c.Get("X-Log-SQL") == "1" {
		ctx, r.statements = storage.WithReadStatements(ctx)
		r.userEmail = strings.Clone(c.Get("X-User-Email"))
		r.userName = strings.Clone(c.Get("X-User-Name"))
		if name, err := url.PathUnescape(r.userName); err == nil {
			r.userName = name
		}
	}
	if timeoutSeconds == nil {
		r.ctx, r.cancel = context.WithCancel(ctx)
		return r, nil
	}
	if *timeoutSeconds <= 0 || *timeoutSeconds > maxTimeoutSeconds {
		return nil, fiber.Map{"error": "timeout_seconds must be a positive number of seconds, at most a day"}
	}
	r.timeout = *timeoutSeconds
	r.ctx, r.cancel = context.WithTimeout(ctx, time.Duration(r.timeout*float64(time.Second)))
	return r, nil
}

func (r *run) end() {
	r.cancel()
	if r.release != nil {
		r.release()
	}
	if r.statements == nil {
		return
	}
	statements := r.statements.List()
	for i, statement := range statements {
		fields := []any{
			"kind", "log_read_sql", "read", r.read, "project_id", r.projectID, "request_id", r.requestID,
			"statement", i + 1, "statements", len(statements),
			"duration_ms", float64(statement.Duration.Microseconds()) / 1000, "sql", statement.SQL,
		}
		if r.userEmail != "" {
			fields = append(fields, "user_email", r.userEmail)
		}
		if r.userName != "" {
			fields = append(fields, "user_name", r.userName)
		}
		if statement.Err != nil {
			logger.L.Warn("Log read SQL", append(fields, "error", statement.Err)...)
		} else {
			logger.L.Info("Log read SQL", fields...)
		}
	}
}

func (r *run) timedOut() bool {
	// clickhouse-go gives its connection the run's deadline, which can
	// fail a read a moment before the context says it is past.
	deadline, ok := r.ctx.Deadline()
	return errors.Is(r.ctx.Err(), context.DeadlineExceeded) || ok && !time.Now().Before(deadline)
}

const shorterRange = "try a shorter time range"

func (r *run) stopped(c *fiber.Ctx, advice string) error {
	message := fmt.Sprintf("the run was stopped after %s s, its timeout: %s",
		strconv.FormatFloat(r.timeout, 'f', -1, 64), advice)
	return c.Status(fiber.StatusGatewayTimeout).JSON(fiber.Map{"errors": []fiber.Map{{"message": message}}})
}

func (r *run) answer(c *fiber.Ctx, body fiber.Map) error {
	body["elapsed_ms"] = time.Since(r.began).Milliseconds()
	return c.JSON(body)
}
