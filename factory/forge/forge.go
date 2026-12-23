package forge

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

type Forge interface {
	// CloneURL is the repository's HTTPS clone URL. It never holds the
	// token: git gets it from the credential helper.
	CloneURL(repository string) (string, error)
	GitBaseURL() string
	GitUser() string
	// CredentialConfig gives the git settings that make git read the
	// token from tokenFile, for the forge's host only. The token is not in
	// the settings.
	CredentialConfig(tokenFile string) ([]GitSetting, error)
	// OpenPR opens a PR. It never merges.
	OpenPR(ctx context.Context, repository string, pr NewPR) (PR, error)
	// UpdatePR changes a PR's title and description; an empty field
	// stays as it is.
	UpdatePR(ctx context.Context, repository string, id int, text PRText) (PR, error)
	PR(ctx context.Context, repository string, id int) (PR, error)
	WIPRef(runID string) (string, error)
	// SaveWIP force-pushes commit, from the checkout at dir, to the Run's
	// work-in-progress ref, and gives the ref.
	SaveWIP(ctx context.Context, dir, repository, runID, commit string) (string, error)
	// DeleteWIP deletes the Run's work-in-progress ref, and the ref
	// <WIP ref>-kept that keeps a save after a person's push. A ref that
	// is not there is not an error.
	DeleteWIP(ctx context.Context, repository, runID string) error
	// DefaultBranch is the repository's default branch ("" for an empty
	// repository).
	DefaultBranch(ctx context.Context, repository string) (string, error)
	// DefaultBranchFile reads the first of paths that is on the
	// repository's default branch, all at the branch's one commit. It
	// gives the path and the content, or "" and no error when none of
	// the paths is there.
	DefaultBranchFile(ctx context.Context, repository string, paths ...string) (string, []byte, error)
	Private(ctx context.Context, repository string) (bool, error)
	// PRComments gives each comment on a PR, the oldest first: general
	// and inline comments, replies, and resolved and deleted ones.
	PRComments(ctx context.Context, repository string, id int) ([]Comment, error)
	PostPRComment(ctx context.Context, repository string, id int, comment NewComment) (Comment, error)
	// PRFacts gives the facts of a PR. With an error, it gives the facts
	// that it read before the error.
	PRFacts(ctx context.Context, repository string, id int) (PRFacts, error)
	// PRCommits gives the PR's commits, oldest first, without the merge
	// commit. complete is false when the forge cut the list.
	PRCommits(ctx context.Context, repository string, id int) (commits []Commit, complete bool, err error)
	// CommitsAfter gives the commits on branch that are not in merge, or
	// that are not older than since, newest first.
	CommitsAfter(ctx context.Context, repository, branch, merge string, since time.Time) ([]Commit, error)
}

// PRFacts are the facts of a PR for its outcome row. A value that the
// forge does not give is nil or "".
type PRFacts struct {
	Opened, Decided *time.Time
	MergeCommit     string
	Base            string
	// Incomplete is true when the forge does not give the time of the
	// decision, or the merge commit from which it comes, but can still do so.
	Incomplete bool
}

// Commit is a commit on a forge. At is the commit time, zero when the forge
// gives none.
type Commit struct {
	Hash, AuthorEmail, Message string
	At                         time.Time
	Bot                        bool
}

// SameHash compares two hashes of which one can be cut. An empty hash is the
// same as no other.
func SameHash(a, b string) bool {
	return a != "" && b != "" && (strings.HasPrefix(a, b) || strings.HasPrefix(b, a))
}

const (
	maxCommitPages = 20
	commitsPerPage = 100
)

func timeIn(value string) *time.Time {
	at, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return nil
	}
	at = at.UTC()
	return &at
}

func timeOrZero(at *time.Time) time.Time {
	if at == nil {
		return time.Time{}
	}
	return *at
}

type Account struct {
	ID, UUID string
	Name     string
	Kind     string
}

const AccountPerson = "user"

func (a Account) Person() bool { return a.Kind == AccountPerson }

type Comment struct {
	ID               int
	Author           Account
	Text             string
	File             string
	Line             int
	Parent           int
	Resolved         bool
	Deleted, Pending bool
	Edited           string
}

type NewComment struct {
	Text   string
	Parent int
}

type PRState string

// The states of a PR. A superseded PR is one that Bitbucket replaced.
const (
	PROpen       PRState = "OPEN"
	PRMerged     PRState = "MERGED"
	PRDeclined   PRState = "DECLINED"
	PRSuperseded PRState = "SUPERSEDED"
)

type PR struct {
	ID          int
	Title       string
	Description string
	Source      string
	Destination string
	State       PRState
	Link        string
}

type NewPR struct {
	Source      string
	Destination string
	Title       string
	Description string
}

type PRText struct {
	Title       string
	Description string
}

type GitSetting struct {
	Key   string
	Value string
}

func GitArgs(settings []GitSetting) []string {
	var args []string
	for _, s := range settings {
		args = append(args, "-c", s.Key+"="+s.Value)
	}
	return args
}

// A push outside refs/heads starts no CI and makes no branch. Some forges
// refuse refs outside refs/heads; there the message's [skip ci] stops CI.
const (
	WIPOutsideBranches = "refs/agent-wip"
	WIPInBranches      = "refs/heads/agent-wip"
)

var runIDPattern = regexp.MustCompile(`^[a-z0-9]{1,64}$`)

func wipRef(place, runID string) (string, error) {
	if place == "" {
		place = WIPOutsideBranches
	}
	if place != WIPOutsideBranches && place != WIPInBranches {
		return "", fmt.Errorf("the place of the work-in-progress refs must be %s or %s, not %q",
			WIPOutsideBranches, WIPInBranches, place)
	}
	if !runIDPattern.MatchString(runID) {
		return "", fmt.Errorf("a Run id has 1 to 64 lower-case letters and digits, not %q", runID)
	}
	return place + "/" + runID, nil
}

type Error struct {
	Forge      string
	Action     string
	Repository string
	Status     int
	Message    string
	Hint       string
	// Unanswered is true when the forge gave no whole answer: it is down,
	// or it is too slow.
	Unanswered bool
	// RateLimited is true when the forge refused the request because it got
	// too many.
	RateLimited bool
}

// An Error that is Unanswered is ErrUnanswered, and one that is RateLimited is
// ErrRateLimited, for errors.Is.
var (
	ErrUnanswered  = errors.New("the forge did not answer")
	ErrRateLimited = errors.New("the forge limits the rate of requests")
)

func (e *Error) Is(target error) bool {
	return target == ErrUnanswered && e.Unanswered || target == ErrRateLimited && e.RateLimited
}

func (e *Error) Error() string {
	var b strings.Builder
	switch {
	case e.Status != 0:
		fmt.Fprintf(&b, "%s refused to %s in %s (HTTP %d: %s)", e.Forge, e.Action, e.Repository, e.Status, e.Message)
	default:
		fmt.Fprintf(&b, "could not %s in %s: %s", e.Action, e.Repository, e.Message)
	}
	if e.Hint != "" {
		b.WriteString(". " + e.Hint)
	}
	return b.String()
}
