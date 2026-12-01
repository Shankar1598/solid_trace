// Package forge reads PRs, commits and CI checks from the forges that host
// a repository: github.com and bitbucket.org. It is the boundary to their
// REST APIs: each call gives the types of this package, and each failure
// is a short error that names the call and the status code. It never puts
// a token or an answer body in an error.
package forge

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"github.com/solidtrace/cli/capture"
)

// Commit is one commit. Hash is the full hash.
type Commit struct {
	Hash    string
	At      time.Time
	Subject string
	// Parents are the full hashes of the parents, the first parent first.
	Parents []string
}

// CheckState is the state of one CI check of a commit. The forge's
// unknown and cancelled states are not a CheckState: such a check is
// dropped.
type CheckState int

const (
	Green CheckState = iota + 1
	Red
	Running
)

func (s CheckState) String() string {
	switch s {
	case Green:
		return "green"
	case Red:
		return "red"
	case Running:
		return "running"
	}
	return "unknown"
}

// Check is one CI check of a commit: a GitHub check run or commit status,
// or a Bitbucket build status.
type Check struct {
	Name, URL string
	State     CheckState
}

// PR is a pull request as the forge has it now.
type PR struct {
	Number int
	Title  string
	URL    string
	// State is "open", "merged" or "closed".
	State string
	// Base is the target branch.
	Base string
	// Head is the source commit now. Bitbucket gives only 12 characters.
	Head string
	// Merge is the merge commit, with its full hash and time. Nil unless
	// the PR is merged.
	Merge  *Commit
	Opened time.Time
}

// Forge reads one repository.
type Forge interface {
	PR(ctx context.Context, number int) (PR, error)
	// PRCommits are the PR's commits, newest first, without the PR's
	// merge commit.
	PRCommits(ctx context.Context, number int) ([]Commit, error)
	// CommitsAfter gives the commits of branch that the commit merge does
	// not hold, oldest first (each parent before its children), at most
	// max: the oldest max. The merge commit itself is not in the list. A
	// forge that cannot give the oldest max gives an error when there are
	// more.
	CommitsAfter(ctx context.Context, branch, merge string, max int) ([]Commit, error)
	// Checks are the CI checks of the commit hash.
	Checks(ctx context.Context, hash string) ([]Check, error)
}

// Config is how to reach the forges.
type Config struct {
	HTTP *http.Client
	// GitHubAPI and BitbucketAPI are the API base URLs. "" is the real
	// one. The tests set a fake.
	GitHubAPI    string
	BitbucketAPI string
	// GitHubToken gives the GitHub token ("": none). It is called only
	// for a GitHub repository. Nil is no token.
	GitHubToken func() string
	// BitbucketEmail and BitbucketToken are BITBUCKET_EMAIL and
	// BITBUCKET_TOKEN: with an email, the token is an Atlassian API token
	// for Basic auth. Else it is an access token for Bearer auth.
	BitbucketEmail string
	BitbucketToken string
}

const (
	gitHubAPI    = "https://api.github.com"
	bitbucketAPI = "https://api.bitbucket.org/2.0"
	userAgent    = "solidtrace"
	// bodyLimit is the most bytes of one answer that a call reads.
	bodyLimit = 16 << 20
)

// ForRemote gives the forge of a git remote URL (ssh, scp or HTTPS form),
// and the start of the URLs of its PRs, as the Review records have them.
// A host other than github.com and bitbucket.org is an error.
func ForRemote(remoteURL string, cfg Config) (Forge, string, error) {
	name, ok := capture.Normalise(remoteURL)
	if !ok {
		return nil, "", fmt.Errorf("%q is not the URL of a repository on a forge", remoteURL)
	}
	host, path, _ := strings.Cut(name, "/")
	if strings.Count(path, "/") != 1 {
		return nil, "", fmt.Errorf("%s is not a repository of the form owner/name", name)
	}
	hc := cfg.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	switch host {
	case "github.com":
		token := ""
		if cfg.GitHubToken != nil {
			token = cfg.GitHubToken()
		}
		base := strings.TrimRight(cmpOr(cfg.GitHubAPI, gitHubAPI), "/")
		return &gitHub{api: api{http: hc, base: base, auth: bearer(token), forge: "GitHub",
				tokenHint: "set GH_TOKEN, or sign in with gh auth login",
				headers:   map[string]string{"Accept": "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28"}},
				repo: base + "/repos/" + path},
			"https://github.com/" + path + "/pull/", nil
	case "bitbucket.org":
		auth := bearer(cfg.BitbucketToken)
		if cfg.BitbucketEmail != "" && cfg.BitbucketToken != "" {
			email, token := cfg.BitbucketEmail, cfg.BitbucketToken
			auth = func(req *http.Request) { req.SetBasicAuth(email, token) }
		}
		base := strings.TrimRight(cmpOr(cfg.BitbucketAPI, bitbucketAPI), "/")
		return &bitbucket{api: api{http: hc, base: base, auth: auth, forge: "Bitbucket",
				tokenHint: "set BITBUCKET_TOKEN, and BITBUCKET_EMAIL for an Atlassian API token"}, repo: base + "/repositories/" + path},
			"https://bitbucket.org/" + path + "/pull-requests/", nil
	}
	return nil, "", fmt.Errorf("the remote is on %s: this command knows github.com and bitbucket.org", host)
}

// GitHubToken is GH_TOKEN, else GITHUB_TOKEN, else the output of gh auth
// token, else "".
func GitHubToken(getenv func(string) string) string {
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if token := strings.TrimSpace(getenv(name)); token != "" {
			return token
		}
	}
	out, err := exec.Command("gh", "auth", "token").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func bearer(token string) func(*http.Request) {
	return func(req *http.Request) {
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}
}

// api sends the calls of one forge.
type api struct {
	http *http.Client
	// base is the API base URL. A call follows a next page only on it, so
	// that the token goes to no other host.
	base      string
	auth      func(*http.Request)
	forge     string
	tokenHint string
	// headers are extra headers of each call.
	headers map[string]string
}

// StatusError is a forge's answer that is not a success.
type StatusError struct {
	Forge  string
	Call   string
	Status int
	// Hint says what to do, "" for none.
	Hint string
}

func (e *StatusError) Error() string {
	text := fmt.Sprintf("%s: %s answered %d", e.Call, e.Forge, e.Status)
	if e.Hint != "" {
		text += " (" + e.Hint + ")"
	}
	return text
}

// get reads the JSON at url into into, and gives the answer's header.
func (a api) get(ctx context.Context, call, url string, into any) (http.Header, error) {
	if !strings.HasPrefix(url, a.base+"/") {
		return nil, fmt.Errorf("%s: %s gave a page that is not on %s", call, a.forge, a.base)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", call, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	for k, v := range a.headers {
		req.Header.Set(k, v)
	}
	a.auth(req)
	resp, err := a.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: reach %s: %w", call, a.forge, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, bodyLimit))
	if err != nil {
		return nil, fmt.Errorf("%s: read the answer of %s: %w", call, a.forge, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, &StatusError{Forge: a.forge, Call: call, Status: resp.StatusCode, Hint: a.hint(resp.StatusCode, body)}
	}
	if err := json.Unmarshal(body, into); err != nil {
		return nil, fmt.Errorf("%s: %s gave an answer that is not the expected JSON", call, a.forge)
	}
	return resp.Header, nil
}

// hint says what to do about a refusal. For a Bitbucket 403 it names the
// scopes that the answer says the token needs.
func (a api) hint(status int, body []byte) string {
	switch status {
	case http.StatusUnauthorized:
		return "the token is missing or not valid: " + a.tokenHint
	case http.StatusForbidden:
		var refusal struct {
			Error struct {
				Detail struct {
					Required []string `json:"required"`
				} `json:"detail"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &refusal) == nil && len(refusal.Error.Detail.Required) > 0 {
			return "the token needs the scope " + strings.Join(refusal.Error.Detail.Required, " and ")
		}
		return "the token cannot read this: " + a.tokenHint
	case http.StatusNotFound:
		return "not found, or the token cannot read the repository: " + a.tokenHint
	}
	return ""
}

func subject(message string) string {
	line, _, _ := strings.Cut(message, "\n")
	return strings.TrimSpace(line)
}

func reverse[T any](s []T) []T {
	for i, j := 0, len(s)-1; i < j; i, j = i+1, j-1 {
		s[i], s[j] = s[j], s[i]
	}
	return s
}
