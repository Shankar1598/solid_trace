package handler

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/solidtrace/event_store/pkg/logger"
)

const busyMessage = "Another large Query is running. Run them one at a time."

type HeavyReads struct {
	slots int
	mu    sync.Mutex
	held  map[string]map[*heavyRead]bool
}

type heavyRead struct {
	key    string
	owner  string
	cancel func()
}

func NewHeavyReads(slots int) *HeavyReads {
	return &HeavyReads{slots: slots, held: map[string]map[*heavyRead]bool{}}
}

func (h *HeavyReads) Take(projectID uint32, query string, from, to time.Time) (release func(), ok bool) {
	return h.take(&heavyRead{key: slotKey(projectID, query, from, to)})
}

func (h *HeavyReads) Replace(owner string, cancel func(), projectID uint32, query string, from, to time.Time) (release func(), ok bool) {
	return h.take(&heavyRead{key: slotKey(projectID, query, from, to), owner: owner, cancel: cancel})
}

func slotKey(projectID uint32, query string, from, to time.Time) string {
	return fmt.Sprintf("%d %d %d %s", projectID, from.UnixNano(), to.UnixNano(), query)
}

func (h *HeavyReads) take(read *heavyRead) (release func(), ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var replaced []*heavyRead
	freed := 0
	for key, reads := range h.held {
		if read.owner == "" || key == read.key {
			continue
		}
		theirs := 0
		for r := range reads {
			if r.owner == read.owner {
				replaced = append(replaced, r)
				theirs++
			}
		}
		if theirs == len(reads) {
			freed++
		}
	}
	if h.slots > 0 && h.held[read.key] == nil && len(h.held)-freed >= h.slots {
		return nil, false
	}
	for _, r := range replaced {
		h.drop(r)
		r.cancel()
	}
	if h.held[read.key] == nil {
		h.held[read.key] = map[*heavyRead]bool{}
	}
	h.held[read.key][read] = true
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.drop(read)
	}, true
}

func (h *HeavyReads) drop(read *heavyRead) {
	reads := h.held[read.key]
	delete(reads, read)
	if len(reads) == 0 {
		delete(h.held, read.key)
	}
}

func (h *HeavyReads) Held() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.held)
}

func (h *LogsHandler) holdSlot(c *fiber.Ctx, run *run, projectID uint32, text string, opts budgetOptions) (answered bool, err error) {
	e := run.estimate
	if !e.Heavy || !opts.CheckBudget && !opts.Force {
		return false, nil
	}
	var release func()
	var ok bool
	if owner := opts.ReplacesReadsOf; owner != "" {
		ctx, stop := context.WithCancelCause(run.ctx)
		run.ctx = ctx
		release, ok = h.HeavyReads.Replace(owner, func() { stop(errReplaced) }, projectID, text, e.From, e.To)
	} else {
		release, ok = h.HeavyReads.Take(projectID, text, e.From, e.To)
	}
	if !ok {
		logger.L.Info("Heavy Log read refused",
			"kind", "log_read_busy", "read", run.read, "project_id", run.projectID, "request_id", run.requestID,
			"bytes", e.Bytes, "forced", e.Forced)
		return true, run.answer(c, fiber.Map{"refusal": ReadRefusal{Message: busyMessage, Busy: true, Estimate: e, TopFiles: []SourceRead{}}})
	}
	run.release = release
	return false, nil
}

var errReplaced = errors.New("replaced by a newer heavy read of its user")

const replacedMessage = "Stopped for the newer large Query you ran. Run them one at a time."

func (r *run) replaced() bool {
	return errors.Is(context.Cause(r.ctx), errReplaced)
}

func (r *run) answerReplaced(c *fiber.Ctx) error {
	logger.L.Info("Heavy Log read replaced",
		"kind", "log_read_replaced", "read", r.read, "project_id", r.projectID, "request_id", r.requestID)
	return r.answer(c, fiber.Map{"refusal": ReadRefusal{Message: replacedMessage, Busy: true, Estimate: r.estimate, TopFiles: []SourceRead{}}})
}
