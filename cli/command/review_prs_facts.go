package command

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/solidtrace/cli/forge"
)

// The facts that review prs finds of one PR after its last review. They
// are pure functions of what the forge and the Review record give. They
// are here, not in package forge, because they join the forge's facts
// with the Review record, and package forge knows only the forges.

// recordReview is what the facts read of one review of a record.
type recordReview struct {
	Start string  `json:"start"`
	Head  *string `json:"head"`
}

// reviewsOf reads the reviews of a record's JSON. A record that does not
// decode has none.
func reviewsOf(record json.RawMessage) []recordReview {
	var r struct {
		Reviews []recordReview `json:"reviews"`
	}
	_ = json.Unmarshal(record, &r)
	return r.Reviews
}

// lastReviewedHead is the head of the review with the latest start, of the
// reviews that have a head. "" when none has one: a record of an older CLI.
func lastReviewedHead(reviews []recordReview) string {
	head := ""
	var at time.Time
	for _, r := range reviews {
		if r.Head == nil || *r.Head == "" {
			continue
		}
		start, _ := time.Parse(time.RFC3339Nano, r.Start)
		if head == "" || start.After(at) {
			head, at = *r.Head, start
		}
	}
	return head
}

// afterReviewFacts are the PR's commits that no review saw.
type afterReviewFacts struct {
	// By is "head" when the commits are those after the last reviewed
	// head, and "time" when they are those after the record was stored.
	By string
	// ReviewedHeadInPR is false when the PR's commits no longer have the
	// reviewed head (a rebase or a force-push), and null when the record
	// has no head.
	ReviewedHeadInPR *bool
	Commits          []forge.Commit
}

// sameCommit compares a full hash with a hash that can be shorter.
func sameCommit(a, b string) bool {
	if len(a) < 7 || len(b) < 7 {
		return false
	}
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

// afterReview gives the commits of the PR (newest first) that came after
// its last review: those after the last reviewed head when the PR still
// has it, else those dated after storedAt, the time when the server stored
// the newest round. They come oldest first.
func afterReview(commits []forge.Commit, reviews []recordReview, storedAt time.Time) afterReviewFacts {
	head := lastReviewedHead(reviews)
	facts := afterReviewFacts{By: "time"}
	if head != "" {
		found := false
		for i, c := range commits {
			if sameCommit(c.Hash, head) {
				facts.By, found = "head", true
				facts.Commits = oldestFirst(commits[:i])
				break
			}
		}
		facts.ReviewedHeadInPR = &found
		if found {
			return facts
		}
	}
	var later []forge.Commit
	for _, c := range commits {
		if c.At.After(storedAt) {
			later = append(later, c)
		}
	}
	facts.Commits = oldestFirst(later)
	return facts
}

func oldestFirst(newestFirst []forge.Commit) []forge.Commit {
	out := make([]forge.Commit, len(newestFirst))
	for i, c := range newestFirst {
		out[len(newestFirst)-1-i] = c
	}
	return out
}

// The results of the CI after a merge.
const (
	ciGreen   = "green"
	ciRed     = "red"
	ciRunning = "running"
	ciNone    = "none"
	ciUnknown = "unknown"
)

// ciWalkLimit is the most commits of the branch, from the merge commit,
// whose checks the walk reads.
const ciWalkLimit = 30

// ciFacts is what the CI of the target branch did after the merge.
type ciFacts struct {
	Result string
	// At is the commit of the result: the first commit with checks, or
	// the commit whose checks still run.
	At *forge.Commit
	// Checks are the red checks of a red result.
	Checks []forge.Check
	// GreenAgainAt is the first later commit whose checks are all green,
	// after a red result. Nil while the branch stays red.
	GreenAgainAt *forge.Commit
	Reason       string
}

// onTheMergesLine keeps the branch commits (oldest first) that hold the
// merge commit: the merge commit, and each later commit with a parent that
// holds it. A commit of a branch that was merged in later, but that does
// not hold the merge, is left out: its checks ran without the PR.
func onTheMergesLine(commits []forge.Commit, merge string) []forge.Commit {
	holds := map[string]bool{}
	var line []forge.Commit
	for _, c := range commits {
		held := sameCommit(c.Hash, merge)
		for _, p := range c.Parents {
			held = held || holds[p]
		}
		if held {
			holds[c.Hash] = true
			line = append(line, c)
		}
	}
	return line
}

// ciAfterMerge walks the target branch's commits (oldest first) from the
// merge commit, at most ciWalkLimit of them, and reads the checks of each
// with checks. It skips a commit with no checks. The first commit with
// checks gives the result: red when one check is red, running when one
// still runs, else green. After red, it looks for the first later commit
// whose checks are all green. A failed read of checks gives unknown, or
// ends the search for green.
func ciAfterMerge(merge forge.Commit, branch string, commits []forge.Commit, checks func(hash string) ([]forge.Check, error)) ciFacts {
	line := onTheMergesLine(commits, merge.Hash)
	if len(line) == 0 {
		return ciFacts{Result: ciUnknown, Reason: "the merge commit " + forge.Short(merge.Hash) + " is not in the commits of " + branch}
	}
	facts := ciFacts{Result: ciNone, Reason: "no CI status on " + branch}
	for _, c := range line[:min(len(line), ciWalkLimit)] {
		found, err := checks(c.Hash)
		if err != nil {
			if facts.Result == ciRed {
				facts.Reason = "the search for green stopped: " + err.Error()
				return facts
			}
			return ciFacts{Result: ciUnknown, Reason: err.Error()}
		}
		if len(found) == 0 {
			continue
		}
		at := c
		if facts.Result == ciRed {
			if allGreen(found) {
				facts.GreenAgainAt = &at
				return facts
			}
			continue
		}
		facts = ciFacts{Result: ciGreen, At: &at}
		for _, check := range found {
			switch check.State {
			case forge.Red:
				facts.Result = ciRed
				facts.Checks = append(facts.Checks, check)
			case forge.Running:
				if facts.Result == ciGreen {
					facts.Result = ciRunning
				}
			}
		}
		if facts.Result != ciRed {
			return facts
		}
	}
	if len(line) > ciWalkLimit {
		if facts.Result == ciRed {
			facts.Reason = fmt.Sprintf("no commit is all green in the %d commits from the merge", ciWalkLimit)
		} else {
			facts.Reason = fmt.Sprintf("no CI status on %s in the %d commits from the merge", branch, ciWalkLimit)
		}
	}
	return facts
}

func allGreen(checks []forge.Check) bool {
	for _, c := range checks {
		if c.State != forge.Green {
			return false
		}
	}
	return true
}
