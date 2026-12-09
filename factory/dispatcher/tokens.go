package dispatcher

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const FactoryScope = "factory"

const mcpScope = "mcp"

const keepFor = 60 * time.Second

const adminRole = "admin"

type person struct {
	// email is the person's email in SolidTrace (the username of the
	// token check), and name their name there ("": none).
	id, email, name string
	organization    organization
	// role is the person's role in the organization.
	role string
	// console is true for Console's own factory token, which Console
	// sends for the signed-in person (consoleTokenType).
	console bool
}

// consoleTokenType is the token_type of the token check for Console's
// own factory token. A CLI login token, an API token and an OAuth token
// have another type.
const consoleTokenType = "console_token"

// admin is true for an Admin of the person's organization.
func (p person) admin() bool { return p.role == adminRole }

type organization struct {
	id, slug string
}

type tokenCheck struct {
	url   string
	token string
	http  *http.Client
	now   func() time.Time

	mu   sync.Mutex
	kept map[[sha256.Size]byte]keptAnswer

	ownMu    sync.Mutex
	own      error
	ownUntil time.Time
	org      organization
}

const ownKeepFor = 10 * time.Second

type keptAnswer struct {
	person person
	until  time.Time
}

const keepLimit = 1000

type refusal struct {
	status  int
	message string
	scope   bool
}

func (r *refusal) Error() string { return r.message }

var errCallerRefused = errors.New("SolidTrace refuses the Dispatcher's own token")

const callerRefused = "the Dispatcher's SolidTrace token is not active: the Admin who made it may have left " +
	"the Organization, or someone revoked it. An Admin must make a new token for the Dispatcher " +
	"(DISPATCHER_SOLIDTRACE_TOKEN) and restart it"

type introspection struct {
	Active        bool   `json:"active"`
	TokenType     string `json:"token_type"`
	Sub           string `json:"sub"`
	Username      string `json:"username"`
	Name          string `json:"name"`
	Scope         string `json:"scope"`
	Exp           int64  `json:"exp"`
	Organizations []struct {
		ID   json.Number `json:"id"`
		Slug string      `json:"slug"`
		Role string      `json:"role"`
	} `json:"organizations"`
}

func (c *tokenCheck) check(ctx context.Context, token string) (person, error) {
	key := sha256.Sum256([]byte(token))
	now := c.now()
	c.mu.Lock()
	kept, ok := c.kept[key]
	c.mu.Unlock()
	if ok && now.Before(kept.until) {
		return kept.person, nil
	}

	answer, err := c.introspect(ctx, token)
	if err != nil {
		return person{}, err
	}
	p, until, err := accept(answer, now)
	if err != nil {
		return person{}, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.kept) >= keepLimit {
		for k, a := range c.kept {
			if !now.Before(a.until) {
				delete(c.kept, k)
			}
		}
	}
	if len(c.kept) < keepLimit {
		c.kept[key] = keptAnswer{person: p, until: until}
	}
	return p, nil
}

func accept(answer introspection, now time.Time) (person, time.Time, error) {
	if !answer.Active {
		return person{}, time.Time{}, &refusal{status: http.StatusUnauthorized,
			message: "the token is not active: run 'solidtrace login' again"}
	}
	until := now.Add(keepFor)
	if answer.Exp != 0 {
		expiry := time.Unix(answer.Exp, 0)
		if !now.Before(expiry) {
			return person{}, time.Time{}, &refusal{status: http.StatusUnauthorized,
				message: "the token expired: run 'solidtrace login' again"}
		}
		if expiry.Before(until) {
			until = expiry
		}
	}
	scopes := strings.Fields(answer.Scope)
	if len(scopes) == 0 || slices.Equal(scopes, []string{mcpScope}) {
		return person{}, time.Time{}, &refusal{status: http.StatusForbidden, scope: true,
			message: "the token acts only over the MCP server (a token made with no scope has only the mcp scope): " +
				"run 'solidtrace login' for a token with the factory scope"}
	}
	if !slices.Contains(scopes, FactoryScope) {
		return person{}, time.Time{}, &refusal{status: http.StatusForbidden, scope: true,
			message: "the token has no factory scope (it has " + strings.Join(scopes, " ") +
				"): run 'solidtrace login' for a token with the factory scope"}
	}
	if len(answer.Organizations) != 1 {
		return person{}, time.Time{}, &refusal{status: http.StatusForbidden,
			message: "the token must act in exactly one Organization"}
	}
	org := answer.Organizations[0]
	return person{
		id:           answer.Sub,
		email:        answer.Username,
		name:         answer.Name,
		organization: organization{id: org.ID.String(), slug: org.Slug},
		role:         org.Role,
		console:      answer.TokenType == consoleTokenType,
	}, until, nil
}

func (c *tokenCheck) introspect(ctx context.Context, token string) (introspection, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+"/oauth/introspect",
		strings.NewReader(url.Values{"token": {token}}.Encode()))
	if err != nil {
		return introspection{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return introspection{}, fmt.Errorf("check the token at SolidTrace: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return introspection{}, fmt.Errorf("check the token at SolidTrace: %w", err)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return introspection{}, errCallerRefused
	}
	if resp.StatusCode != http.StatusOK {
		return introspection{}, fmt.Errorf("check the token at SolidTrace: SolidTrace answered %d", resp.StatusCode)
	}
	var answer introspection
	if err := json.Unmarshal(body, &answer); err != nil {
		return introspection{}, fmt.Errorf("check the token at SolidTrace: %w", err)
	}
	return answer, nil
}

func (c *tokenCheck) ownToken(ctx context.Context) error {
	c.ownMu.Lock()
	defer c.ownMu.Unlock()
	now := c.now()
	if now.Before(c.ownUntil) {
		return c.own
	}
	c.own = c.checkOwnToken(context.WithoutCancel(ctx))
	c.ownUntil = now.Add(ownKeepFor)
	return c.own
}

func (c *tokenCheck) checkOwnToken(ctx context.Context) error {
	answer, err := c.introspect(ctx, c.token)
	if errors.Is(err, errCallerRefused) || (err == nil && !answer.Active) {
		return errors.New(callerRefused)
	}
	if err != nil {
		return fmt.Errorf("the Dispatcher could not reach SolidTrace at %s: %w", c.url, err)
	}
	if len(answer.Organizations) == 1 {
		c.org = organization{id: answer.Organizations[0].ID.String(), slug: answer.Organizations[0].Slug}
	}
	return nil
}

var errOwnOrganization = errors.New("the Dispatcher's SolidTrace token must act in exactly one Organization: " +
	"an Admin must make a new token for the Dispatcher (DISPATCHER_SOLIDTRACE_TOKEN) and restart it")

func (c *tokenCheck) organization(ctx context.Context) (organization, error) {
	c.ownMu.Lock()
	defer c.ownMu.Unlock()
	if c.org.id != "" {
		return c.org, nil
	}
	answer, err := c.introspect(context.WithoutCancel(ctx), c.token)
	if err == nil && !answer.Active {
		err = errCallerRefused
	}
	if err != nil {
		return organization{}, err
	}
	if len(answer.Organizations) != 1 {
		return organization{}, errOwnOrganization
	}
	c.org = organization{id: answer.Organizations[0].ID.String(), slug: answer.Organizations[0].Slug}
	return c.org, nil
}
