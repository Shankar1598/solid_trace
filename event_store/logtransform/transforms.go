package logtransform

import (
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/solidtrace/event_store/ingest/normalise"
	"github.com/solidtrace/event_store/models"
	"github.com/solidtrace/event_store/pkg/clock"
	"github.com/solidtrace/event_store/storage"
	"github.com/solidtrace/event_store/vrl"
)

type Console interface {
	LogTransform(projectID uint32) (storage.LogTransformVersion, error)
	LogRetentionDays(projectID uint32) (int, error)
}

const errorAttribute = "solidtrace.transform_error"

const maxErrorBytes = 1 << 10

const logsPerRun = 500

type Transforms struct {
	console Console
	clock   clock.Clock

	mu       sync.Mutex
	projects map[uint32]*current

	arrivals arrivals
}

type current struct {
	versionID    int64
	program      *vrl.Program
	compileError string
	counts       counts
}

func New(console Console, clock clock.Clock) *Transforms {
	return &Transforms{console: console, clock: clock, projects: make(map[uint32]*current)}
}

func (t *Transforms) Apply(projectID uint32, batches []storage.LogBatch) ([]storage.LogBatch, error) {
	fresh := t.arrivals.freshFrom(projectID, batches)
	out, err := t.apply(projectID, batches, fresh)
	if err == nil {
		t.arrivals.add(projectID, batches[fresh:])
	}
	return out, err
}

func (t *Transforms) apply(projectID uint32, batches []storage.LogBatch, fresh int) ([]storage.LogBatch, error) {
	version, err := t.console.LogTransform(projectID)
	if err != nil {
		return nil, fmt.Errorf("read log transform: %w", err)
	}
	c := t.current(projectID, version)
	if c == nil {
		return batches, nil
	}
	if c.program == nil {
		failed := int64(logCount(batches[fresh:]))
		c.counts.add(tally{processed: failed, failed: failed})
		return failAll(batches, c.compileError), nil
	}
	retentionDays, err := t.console.LogRetentionDays(projectID)
	if err != nil {
		return nil, fmt.Errorf("read retention: %w", err)
	}
	return c.run(batches, fresh, retentionDays), nil
}

func (t *Transforms) current(projectID uint32, version storage.LogTransformVersion) *current {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.projects[projectID]
	if c != nil && c.versionID == version.ID {
		return c
	}
	if c != nil {
		c.free()
		delete(t.projects, projectID)
	}
	if empty(version.Program) {
		return nil
	}
	c = &current{versionID: version.ID}
	program, diagnostics := vrl.Compile(version.Program)
	if program == nil {
		c.compileError = compileError(diagnostics)
	}
	c.program = program
	t.projects[projectID] = c
	return c
}

func (t *Transforms) Close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for projectID, c := range t.projects {
		c.free()
		delete(t.projects, projectID)
	}
}

func (c *current) free() {
	if c.program != nil {
		c.program.Free()
	}
}

func compileError(diagnostics []vrl.Diagnostic) string {
	var errors []string
	for _, d := range diagnostics {
		if isError(d) {
			errors = append(errors, strings.TrimSpace(problem(d).Text))
		}
	}
	return "the Log transform doesn't compile: " + strings.Join(errors, "\n")
}

func failAll(batches []storage.LogBatch, why string) []storage.LogBatch {
	out := make([]storage.LogBatch, len(batches))
	for i, batch := range batches {
		out[i] = storage.LogBatch{ID: batch.ID, Logs: make([]models.Log, len(batch.Logs))}
		for j, log := range batch.Logs {
			out[i].Logs[j] = failed(log, why)
		}
	}
	return out
}

func failed(log models.Log, why string) models.Log {
	log.Attributes.String = maps.Clone(log.Attributes.String)
	if log.Attributes.String == nil {
		log.Attributes.String = make(map[string]string, 1)
	}
	log.Attributes.String[errorAttribute] = cut(why, maxErrorBytes)
	return log
}

func cut(s string, max int) string {
	if len(s) <= max {
		return s
	}
	end := max
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

func (c *current) run(batches []storage.LogBatch, fresh int, retentionDays int) []storage.LogBatch {
	var logs []models.Log
	var batchOf []int
	out := make([]storage.LogBatch, len(batches))
	receipts := make([]normalise.Receipt, len(batches))
	for i, batch := range batches {
		out[i].ID = batch.ID
		receipts[i] = normalise.Receipt{At: receivedAt(batch.ID), RetentionDays: retentionDays}
		for _, log := range batch.Logs {
			logs = append(logs, log)
			batchOf = append(batchOf, i)
		}
	}

	started := time.Now()
	outcomes := runProgram(c.program, logs, func(i int) normalise.Receipt { return receipts[batchOf[i]] })
	took := time.Since(started)

	var counted tally
	for i, o := range outcomes {
		if !o.dropped {
			out[batchOf[i]].Logs = append(out[batchOf[i]].Logs, o.log)
		}
		if batchOf[i] >= fresh {
			counted.add(o)
		}
	}
	if counted.processed > 0 {
		counted.took = took * time.Duration(counted.processed) / time.Duration(len(logs))
		c.counts.add(counted)
	}
	return out
}

type outcome struct {
	log     models.Log
	dropped bool
	err     string
}

func runProgram(program *vrl.Program, logs []models.Log, receipt func(i int) normalise.Receipt) []outcome {
	out := make([]outcome, len(logs))
	for start := 0; start < len(logs); start += logsPerRun {
		part := logs[start:min(start+logsPerRun, len(logs))]
		views := make([]map[string]any, len(part))
		for i, log := range part {
			views[i] = view(log)
		}
		results, err := program.Run(views)
		if err != nil {
			results = make([]vrl.Outcome, len(part))
			for i := range results {
				results[i].Error = err.Error()
			}
		}
		for i, log := range part {
			out[start+i] = stored(log, results[i], receipt(start+i))
		}
	}
	return out
}

func receivedAt(batchID uuid.UUID) time.Time {
	sec, nsec := batchID.Time().UnixTime()
	return time.Unix(sec, nsec).UTC()
}

func stored(arrived models.Log, result vrl.Outcome, r normalise.Receipt) outcome {
	switch {
	case result.Dropped:
		return outcome{dropped: true}
	case result.Error != "":
		return failure(arrived, result.Error)
	}
	kept := keptNames(arrived.Attributes)
	for _, name := range kept {
		if !normalise.IsField(name) {
			forget(result.Log, name)
		}
	}
	log, normalised, err := normalise.Transformed(result.Log, r)
	switch {
	case err != nil:
		return failure(arrived, err.Error())
	case normalised == normalise.Dropped:
		return failure(arrived, "the Log the program returned is over 1 MB")
	}
	log.ID = arrived.ID
	for _, name := range kept {
		keep(arrived.Attributes, &log.Attributes, name)
	}
	return outcome{log: log}
}

func failure(arrived models.Log, why string) outcome {
	return outcome{log: failed(arrived, why), err: cut(why, maxErrorBytes)}
}
