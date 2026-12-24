package review

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
)

// ReviewerFile is the file where one reviewer writes its findings. Its maps
// have the fields that CheckReviewerFile accepts.
type ReviewerFile struct {
	Reviewer      string           `json:"reviewer"`
	Findings      []map[string]any `json:"findings"`
	Confirmations []map[string]any `json:"confirmations"`
	Dropped       []map[string]any `json:"dropped"`
	Coverage      string           `json:"coverage"`
}

func CheckReviewerFile(data []byte) (ReviewerFile, []string) {
	v, problem := oneJSON(data)
	if problem != "" {
		return ReviewerFile{}, []string{problem}
	}
	c := blockChecker{}
	c.reviewerFile(v)
	if len(c.problems) > 0 {
		return ReviewerFile{}, c.problems
	}
	var f ReviewerFile
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	_ = dec.Decode(&f)
	return f, nil
}

func (c *blockChecker) reviewerFile(v any) {
	m, ok := c.object("the file", v, []string{"reviewer", "findings", "confirmations", "dropped", "coverage"}, nil)
	if !ok {
		return
	}
	c.text(m, "", "reviewer", false)
	c.text(m, "", "coverage", false)
	for i, f := range c.list(m, "", "findings") {
		path := fmt.Sprintf("findings[%d]", i)
		r, _ := c.object(path, f, []string{"kind", "severity", "category", "file", "line", "title", "scenario"}, []string{"rule"})
		c.whatWasFound(r, path+".")
		c.text(r, path+".", "rule", true)
	}
	for i, conf := range c.list(m, "", "confirmations") {
		path := fmt.Sprintf("confirmations[%d]", i)
		r, _ := c.object(path, conf, []string{"ask"}, nil)
		c.text(r, path+".", "ask", false)
	}
	for i, d := range c.list(m, "", "dropped") {
		path := fmt.Sprintf("dropped[%d]", i)
		r, _ := c.object(path, d, []string{"title", "why"}, nil)
		c.text(r, path+".", "title", false)
		c.text(r, path+".", "why", false)
	}
}

func (f ReviewerFile) source(i int) string { return fmt.Sprintf("%s:%d", f.Reviewer, i+1) }

type reviewerFinding struct {
	reviewer string
	fields   map[string]any
	usedBy   string
}

// MergeBlock is the run block of data with the findings that its from fields
// name in files. CheckBlock checks the result.
func MergeBlock(data []byte, files []ReviewerFile) ([]byte, []string) {
	v, problem := oneJSON(data)
	if problem != "" {
		return nil, []string{problem}
	}
	b, _ := v.(map[string]any)
	if _, isRun := b["run"]; !isRun {
		return nil, []string{`the block: no "run": give the files of the reviewers only with a run block`}
	}
	var problems []string
	sources := map[string]*reviewerFinding{}
	seen := map[string]bool{}
	for _, f := range files {
		if seen[f.Reviewer] {
			problems = append(problems, fmt.Sprintf("the files: the reviewer %q has more than one file", f.Reviewer))
		}
		seen[f.Reviewer] = true
		for i, fields := range f.Findings {
			sources[f.source(i)] = &reviewerFinding{reviewer: f.Reviewer, fields: fields}
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}
	findings, _ := b["findings"].([]any)
	for i, f := range findings {
		if m, ok := f.(map[string]any); ok && m["from"] != nil {
			problems = append(problems, mergeFinding(fmt.Sprintf("findings[%d]", i), m, sources)...)
		}
	}
	for _, f := range files {
		for i := range f.Findings {
			if name := f.source(i); sources[name].usedBy == "" {
				problems = append(problems, name+" has no decision")
			}
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}
	if _, ok := b["confirmations"]; !ok {
		all := []any{}
		for _, f := range files {
			for _, c := range f.Confirmations {
				all = append(all, map[string]any{"id": fmt.Sprintf("C%d", len(all)+1), "reviewer": f.Reviewer, "ask": c["ask"]})
			}
		}
		b["confirmations"] = all
	}
	if _, ok := b["dropped"]; !ok {
		all := []any{}
		for _, f := range files {
			for _, d := range f.Dropped {
				all = append(all, map[string]any{"reviewer": f.Reviewer, "title": d["title"], "why": d["why"]})
			}
		}
		b["dropped"] = all
	}
	return compactJSON(b), nil
}

// mergeFinding changes m, which names its source and the decision, to a
// finding of the block.
func mergeFinding(path string, m map[string]any, sources map[string]*reviewerFinding) []string {
	var problems []string
	names, isList := m["from"].([]any)
	if !isList {
		names = []any{m["from"]}
	}
	if len(names) == 0 {
		problems = append(problems, path+".from: is empty")
	}
	var found []*reviewerFinding
	for _, n := range names {
		name, _ := n.(string)
		s := sources[name]
		switch {
		case s == nil:
			problems = append(problems, fmt.Sprintf("%s.from: %s is not a finding of the files", path, show(n)))
		case s.usedBy != "":
			problems = append(problems, fmt.Sprintf("%s.from: %s is in %s already", path, name, s.usedBy))
		default:
			s.usedBy = path + ".from"
			found = append(found, s)
		}
	}
	decision, hasDecision := m["decision"]
	why, hasWhy := m["why"]
	_, hasEvents := m["events"]
	switch {
	case hasEvents && (hasDecision || hasWhy):
		problems = append(problems, path+`: has "events" and a "decision" or a "why": put them in the events`)
	case !hasEvents && !hasDecision:
		problems = append(problems, path+`: no "decision"`)
	}
	if len(problems) > 0 {
		return problems
	}
	if hasDecision {
		triage := map[string]any{"type": "triage", "decision": decision}
		if hasWhy {
			triage["why"] = why
		}
		m["events"] = []any{map[string]any{"type": "found"}, triage}
	}
	for _, k := range []string{"from", "decision", "why"} {
		delete(m, k)
	}
	set := func(k string, v any) {
		if _, given := m[k]; !given {
			m[k] = v
		}
	}
	set("reviewer", found[0].reviewer)
	for k, v := range found[0].fields {
		if k != "rule" {
			set(k, v)
		}
	}
	var also []any
	for _, s := range found[1:] {
		if s.reviewer != found[0].reviewer && !slices.Contains(also, any(s.reviewer)) {
			also = append(also, s.reviewer)
		}
	}
	if len(also) > 0 {
		set("also", also)
	}
	return nil
}
