package dispatcher

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/forge"
)

// checkArtifacts checks the wrapper's part of a report: the checks and the
// artifact paths.
func checkArtifacts(r dispatcherapi.Report) string {
	if len(r.Checks) > dispatcherapi.MaxChecks {
		return fmt.Sprintf("a report has at most %d checks", dispatcherapi.MaxChecks)
	}
	for _, c := range r.Checks {
		if len(c.Output) > dispatcherapi.MaxCheckOutput || len(c.Command) > dispatcherapi.MaxCheckText || len(c.Name) > dispatcherapi.MaxCheckText ||
			!utf8.ValidString(c.Output+c.Command+c.Name) {
			return fmt.Sprintf("a check has a command and a name of UTF-8 text, at most %d bytes each, and at most "+
				"%d bytes of output", dispatcherapi.MaxCheckText, dispatcherapi.MaxCheckOutput)
		}
	}
	if len(r.Artifacts) > dispatcherapi.MaxArtifacts {
		return fmt.Sprintf("a report names at most %d artifact paths", dispatcherapi.MaxArtifacts)
	}
	for _, p := range r.Artifacts {
		if !strings.HasPrefix(p, "artifacts/") || len(p) > dispatcherapi.MaxArtifactPath || !utf8.ValidString(p) {
			return fmt.Sprintf("an artifact path is artifacts/<path>, at most %d bytes", dispatcherapi.MaxArtifactPath)
		}
	}
	if r.DeliveredMessages < 0 {
		return "the delivered-message counter cannot be less than 0"
	}
	return ""
}

// doneFlags are the flags of a done Run whose last report has checks:
// no artifacts when no check passed, and No PR when the Run has no PR. A
// PR opens only from the Run's pushed branch, so a PR is also the proof
// of the push.
func doneFlags(checks []dispatcherapi.CheckResult, prID int) []string {
	flags := []string{}
	if !anyPassed(checks) {
		flags = append(flags, dispatcherapi.FlagNoArtifacts)
	}
	if prID == 0 {
		flags = append(flags, dispatcherapi.FlagNoPR)
	}
	return flags
}

func anyPassed(checks []dispatcherapi.CheckResult) bool {
	for _, c := range checks {
		if c.Passed {
			return true
		}
	}
	return false
}

func runFlags(state, stored string) []string {
	if state != dispatcherapi.StateDone || stored == "" {
		return nil
	}
	var flags []string
	if json.Unmarshal([]byte(stored), &flags) != nil || len(flags) == 0 {
		return nil
	}
	return flags
}

func jsonList[T any](v []T) (string, error) {
	if len(v) == 0 {
		return "", nil
	}
	b, err := json.Marshal(v)
	return string(b), err
}

func unmarshalList[T any](s string, v *[]T) error {
	if s == "" {
		*v = nil
		return nil
	}
	return json.Unmarshal([]byte(s), v)
}

func nonNil[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}

func (s *store) lastChecks(runID string) ([]dispatcherapi.CheckResult, bool, error) {
	var stored string
	err := s.db.QueryRow(`SELECT report_checks FROM executions WHERE run_id = ? AND report_outcome != ''
		ORDER BY dispatched_at DESC, rowid DESC LIMIT 1`, runID).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var checks []dispatcherapi.CheckResult
	err = unmarshalList(stored, &checks)
	return checks, true, err
}

func (s *store) runLink(config Config, runID string) (string, error) {
	var slug string
	err := s.db.QueryRow(`SELECT organization_slug FROM runs WHERE id = ?`, runID).Scan(&slug)
	return config.SolidTraceURL + "/" + slug + "/runs/" + runID, err
}

func evidenceBlock(checks []dispatcherapi.CheckResult, runLink string) string {
	var b strings.Builder
	b.WriteString(dispatcherapi.EvidenceStart + "\n---\n\n**Evidence** (the factory ran these checks)\n\n")
	if len(checks) == 0 {
		b.WriteString("No check ran.\n")
	}
	for _, c := range checks {
		verdict := "pass"
		if !c.Passed {
			verdict = "fail"
		}
		label := "`" + strings.ReplaceAll(c.Command, "`", "'") + "`"
		if c.Name != "" {
			label = c.Name + " " + label
		}
		fmt.Fprintf(&b, "- %s: %s (exit status %d)\n", verdict, label, c.ExitStatus)
	}
	if !anyPassed(checks) {
		b.WriteString("\n**no artifacts**: no check passed.\n")
	}
	fmt.Fprintf(&b, "\nRun: %s\n%s", runLink, dispatcherapi.EvidenceEnd)
	return b.String()
}

func withoutBlock(description string) string {
	for {
		start := strings.Index(description, dispatcherapi.EvidenceStart)
		if start < 0 {
			return strings.TrimSpace(description)
		}
		end := strings.Index(description[start:], dispatcherapi.EvidenceEnd)
		if end < 0 {
			return strings.TrimSpace(description[:start])
		}
		description = description[:start] + description[start+end+len(dispatcherapi.EvidenceEnd):]
	}
}

func (d *Dispatcher) withBlock(runID, description string) (string, error) {
	text := withoutBlock(description)
	checks, reported, err := d.store.lastChecks(runID)
	if err != nil || !reported {
		return text, err
	}
	link, err := d.store.runLink(d.config, runID)
	if err != nil {
		return text, err
	}
	block := evidenceBlock(checks, link)
	if text == "" {
		return block, nil
	}
	return text + "\n\n" + block, nil
}

func (d *Dispatcher) writeEvidenceBlock(e storedExecution) {
	defer d.prLocks.lock(e.runID)()
	ctx, cancel := context.WithTimeout(context.Background(), dispatcherapi.PRBudget)
	defer cancel()
	fail := func(err error) {
		d.warn("the Dispatcher could not write the Evidence block in the Run's PR", "run.id", e.runID,
			"error", err.Error())
	}
	target, err := d.store.prTarget(e.runID)
	if err != nil {
		fail(err)
		return
	}
	if target.prID == 0 {
		return
	}
	settings, err := d.store.settings(e.organizationID, e.projectID)
	if err != nil {
		fail(err)
		return
	}
	if target.repository == "" {
		target.repository = settings.Repository
	}
	f, err := d.projectForge(e.organizationID, settings.Connection)
	if err != nil {
		fail(err)
		return
	}
	pr, err := f.PR(ctx, target.repository, target.prID)
	if err != nil {
		fail(err)
		return
	}
	description, err := d.withBlock(e.runID, pr.Description)
	if err != nil {
		fail(err)
		return
	}
	if description == pr.Description {
		return
	}
	if _, err := f.UpdatePR(ctx, target.repository, target.prID, forge.PRText{Description: description}); err != nil {
		fail(err)
	}
}

func (d *Dispatcher) afterReport(e storedExecution) {
	d.loops.Add(1)
	go func() {
		defer d.loops.Done()
		d.writeEvidenceBlock(e)
	}()
}
