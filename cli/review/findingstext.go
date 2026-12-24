package review

import (
	"fmt"
	"slices"
	"strings"
)

// bugCategories are the categories of a finding that a test can show.
var bugCategories = []string{"correctness", "spec", "security", "availability", "performance", "data-loss"}

// FindingsText gives the findings of a reviewer's file, or the findings to
// fix of a run block, as text for an agent. bugs keeps only the findings that
// a test can show, and leaves out the rest of the text.
func FindingsText(data []byte, bugs bool) (string, []string) {
	v, _ := oneJSON(data)
	if b, _ := v.(map[string]any); b["run"] != nil {
		if _, problems := CheckBlock(data); len(problems) > 0 {
			return "", problems
		}
		return toFix(b, bugs), nil
	}
	f, problems := CheckReviewerFile(data)
	if len(problems) > 0 {
		return "", problems
	}
	return f.text(bugs), nil
}

func isBug(finding map[string]any) bool {
	category, _ := finding["category"].(string)
	return slices.Contains(bugCategories, category)
}

func toFix(block map[string]any, bugs bool) string {
	var out strings.Builder
	var ids []string
	for _, f := range block["findings"].([]any) {
		f := f.(map[string]any)
		decision := lastDecision(f["events"].([]any), func(e any) (string, bool) {
			d, ok := e.(map[string]any)["decision"].(string)
			return d, ok
		})
		if decision != "fix" || bugs && !isBug(f) {
			continue
		}
		id := f["id"].(string)
		ids = append(ids, id)
		writeFinding(&out, f, id, place(f), f["reviewer"], f["severity"], f["category"])
	}
	switch {
	case len(ids) == 0 && bugs:
		return fmt.Sprintf("run %v: no bugs to fix\n", block["run"])
	case len(ids) == 0:
		return fmt.Sprintf("run %v: no findings to fix\n", block["run"])
	case !bugs:
		fmt.Fprintf(&out, "Trailer: %s run %v: %s\n", reviewTrailer, block["run"], strings.Join(ids, ", "))
	}
	return out.String()
}

func (f ReviewerFile) text(bugs bool) string {
	var out strings.Builder
	for i, m := range f.Findings {
		if bugs && !isBug(m) {
			continue
		}
		rule := m["rule"]
		if rule == nil {
			rule = "none"
		}
		writeFinding(&out, m, f.source(i), place(m), m["kind"], m["severity"], m["category"], fmt.Sprintf("rule: %v", rule))
	}
	if out.Len() == 0 {
		none := "no findings"
		if bugs {
			none = "no bugs"
		}
		fmt.Fprintf(&out, "%s: %s\n", f.Reviewer, none)
	}
	if bugs {
		return out.String()
	}
	for _, c := range f.Confirmations {
		fmt.Fprintf(&out, "Confirm: %v\n", c["ask"])
	}
	for _, d := range f.Dropped {
		fmt.Fprintf(&out, "Dropped: %v: %v\n", d["title"], d["why"])
	}
	fmt.Fprintf(&out, "Coverage: %s\n", f.Coverage)
	return out.String()
}

func writeFinding(out *strings.Builder, f map[string]any, head ...any) {
	parts := make([]string, len(head))
	for i, h := range head {
		parts[i] = fmt.Sprint(h)
	}
	fmt.Fprintf(out, "%s\n   Title: %v\n   Scenario: %v\n", strings.Join(parts, " · "), f["title"], f["scenario"])
}

func place(f map[string]any) string {
	switch {
	case f["file"] == nil:
		return "no file"
	case f["line"] == nil:
		return fmt.Sprint(f["file"])
	}
	return fmt.Sprintf("%v:%v", f["file"], f["line"])
}
