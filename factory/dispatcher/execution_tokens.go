package dispatcher

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const tokenMargin = time.Hour

const maxRunSessions = 32

var sessionScopes = []string{"sessions:write", "sessions:read"}

var mcpScopes = []string{"mcp:read"}

var devEnvironmentTokenScopes = []string{"sessions:write", "mcp"}

// sessionIDPattern is an Agent session id as Claude Code makes it: a UUID
// in lower case.
var sessionIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

var (
	errOtherRun        = errors.New("the Agent session belongs to another Run")
	errTooManySessions = fmt.Errorf("a Run can have at most %d Agent sessions", maxRunSessions)
	// errNoAnswer marks a child token call that a short outage of SolidTrace
	// explains: no answer, or a 5xx answer.
	errNoAnswer = errors.New("SolidTrace did not answer")
)

// A Dev environment token that SolidTrace did not give gets more tries,
// only within signInRetryWithin of the first try: a SolidTrace that hangs
// (10 s for each try) gets one try, so the wrapper's task call (30 s)
// does not end first.
const (
	signInTries       = 3
	signInRetryWithin = 5 * time.Second
)

type childTokens struct {
	url, token string
	http       *http.Client
	ofStarter  bool
}

type child struct {
	name       string
	scopes     []string
	expires    time.Time
	sessionIDs []string
	projectID  string
}

func (c *childTokens) make(ctx context.Context, want child) (id, secret string, err error) {
	request := map[string]any{"name": want.name, "scopes": want.scopes,
		"expires_at": want.expires.UTC().Format(time.RFC3339)}
	if want.sessionIDs != nil {
		request["agent_session_ids"] = want.sessionIDs
	}
	if want.projectID != "" {
		request["project_id"] = want.projectID
	}
	body, _ := json.Marshal(request)
	resp, err := c.send(ctx, http.MethodPost, c.url+"/api/child_tokens", body)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", errNoAnswer, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 == 5 {
		return "", "", fmt.Errorf("%w: it answered %d: %s", errNoAnswer, resp.StatusCode, bytes.TrimSpace(b))
	}
	if resp.StatusCode != http.StatusCreated {
		return "", "", fmt.Errorf("SolidTrace answered %d: %s", resp.StatusCode, bytes.TrimSpace(b))
	}
	var answer struct {
		APIToken struct {
			ID json.Number `json:"id"`
		} `json:"api_token"`
		Secret string `json:"secret"`
	}
	if err := json.Unmarshal(b, &answer); err != nil || answer.Secret == "" || answer.APIToken.ID == "" {
		return "", "", fmt.Errorf("SolidTrace's answer has no token: %s", bytes.TrimSpace(b))
	}
	return answer.APIToken.ID.String(), answer.Secret, nil
}

func (c *childTokens) revoke(ctx context.Context, id string) error {
	resp, err := c.send(ctx, http.MethodDelete, c.url+"/api/child_tokens/"+url.PathEscape(id), nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotFound {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		return fmt.Errorf("SolidTrace answered %d: %s", resp.StatusCode, bytes.TrimSpace(b))
	}
	return nil
}

func (c *childTokens) send(ctx context.Context, method, url string, body []byte) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = cancelOnClose{resp.Body, cancel}
	return resp, nil
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

func (d *Dispatcher) sessionToken(ctx context.Context, e storedExecution, started time.Time) (dispatcherapi.SessionToken, error) {
	ids, current, err := d.store.runSessions(e.runID)
	if err != nil {
		return dispatcherapi.SessionToken{}, err
	}
	expires, err := d.executionExpiry(e, started)
	if err != nil {
		return dispatcherapi.SessionToken{}, err
	}
	secret, err := d.executionToken(ctx, e, d.children, child{name: "Execution " + e.id + " of Run " + e.runID,
		scopes: sessionScopes, expires: expires, sessionIDs: ids})
	if err != nil {
		return dispatcherapi.SessionToken{}, fmt.Errorf("make the Execution's token: %w", err)
	}
	return dispatcherapi.SessionToken{Token: secret, ExpiresAt: expires, AgentSessionIDs: ids, SessionID: current}, nil
}

func (d *Dispatcher) mcpToken(ctx context.Context, e storedExecution, started time.Time) (*dispatcherapi.MCPToken, error) {
	if e.projectID == "" {
		return nil, errors.New("the Run has no SolidTrace Project id")
	}
	expires, err := d.executionExpiry(e, started)
	if err != nil {
		return nil, err
	}
	secret, err := d.executionToken(ctx, e, d.children, child{name: "MCP of Execution " + e.id + " of Run " + e.runID,
		scopes: mcpScopes, expires: expires, projectID: e.projectID})
	if err != nil {
		return nil, fmt.Errorf("make the Run's MCP token: %w", err)
	}
	return &dispatcherapi.MCPToken{Token: secret, ExpiresAt: expires, URL: d.config.SolidTraceURL + "/mcp"}, nil
}

func (d *Dispatcher) devEnvironmentToken(ctx context.Context, e storedExecution, run startedRun) (*dispatcherapi.DevEnvironmentToken, error) {
	parent, err := d.starterChildren(e.runID)
	if errors.Is(err, errNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	expires := run.startedAt.Add(run.limits.Total() - run.limits.Used() + tokenMargin).UTC().Truncate(time.Second)
	want := child{name: "Dev environment " + e.runID, scopes: devEnvironmentTokenScopes, expires: expires}
	first := time.Now()
	secret, err := d.executionToken(ctx, e, parent, want)
	for try, wait := 2, time.Second; errors.Is(err, errNoAnswer) && try <= signInTries &&
		time.Since(first)+wait <= signInRetryWithin; try, wait = try+1, 2*wait {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("make the Dev environment token: %w", err)
		case <-time.After(wait):
		}
		secret, err = d.executionToken(ctx, e, parent, want)
	}
	if err != nil {
		return nil, fmt.Errorf("make the Dev environment token: %w", err)
	}
	person, organization, err := d.store.runStarter(e.runID)
	if err != nil {
		return nil, err
	}
	return &dispatcherapi.DevEnvironmentToken{URL: d.config.SolidTraceURL, MCPURL: d.config.SolidTraceURL + "/mcp",
		IngestURL: d.config.ingestURL(), Token: secret, ExpiresAt: expires, Person: person,
		Organization: organization}, nil
}

func (d *Dispatcher) starterChildren(runID string) (*childTokens, error) {
	token, err := d.store.starterToken(signInToken, runID)
	if err != nil {
		return nil, err
	}
	return &childTokens{url: d.children.url, token: token, http: d.children.http, ofStarter: true}, nil
}

func (d *Dispatcher) executionExpiry(e storedExecution, started time.Time) (time.Time, error) {
	limit, err := d.store.totalLimit(e.id)
	if err != nil {
		return time.Time{}, err
	}
	return started.Add(limit + tokenMargin).UTC().Truncate(time.Second), nil
}

func (d *Dispatcher) executionToken(ctx context.Context, e storedExecution, parent *childTokens, want child) (string, error) {
	id, secret, err := parent.make(context.WithoutCancel(ctx), want)
	if err != nil {
		return "", err
	}
	if err := d.store.addExecutionToken(e.id, id, want.expires, parent.ofStarter); err != nil {
		if rerr := parent.revoke(context.Background(), id); rerr != nil {
			d.log.Warn("could not revoke a child token", "execution", e.id, "token", id, "error", rerr)
		}
		return "", err
	}
	return secret, nil
}

func (d *Dispatcher) token(w http.ResponseWriter, r *http.Request, e storedExecution) {
	var req dispatcherapi.TokenRequest
	if !decode(w, r, &req, "the body must be a JSON object with agent_session_id") {
		return
	}
	if req.AgentSessionID != "" && !sessionIDPattern.MatchString(req.AgentSessionID) {
		writeProblem(w, http.StatusBadRequest, "an Agent session id is a UUID in lower case, not "+quote(req.AgentSessionID))
		return
	}
	if req.AgentSessionID != "" && req.NewSession {
		writeProblem(w, http.StatusBadRequest, "a call with new_session takes no agent_session_id")
		return
	}
	started, err := d.store.runningSince(e.id)
	switch {
	case err == nil && req.AgentSessionID != "":
		err = d.store.addRunSession(e.id, req.AgentSessionID, d.now())
	case err == nil && req.NewSession:
		err = d.store.newCurrentSession(e.id, d.now())
	}
	var tok dispatcherapi.SessionToken
	if err == nil {
		tok, err = d.sessionToken(r.Context(), e, started)
	}
	switch {
	case errors.Is(err, errEnded):
		writeProblem(w, http.StatusConflict, "the Execution is not running: "+errEnded.Error()+" or has not started")
	case errors.Is(err, errOtherRun), errors.Is(err, errTooManySessions):
		writeProblem(w, http.StatusConflict, err.Error())
	case err != nil:
		d.log.Error("could not give an Execution a token", "execution", e.id, "error", err)
		writeProblem(w, http.StatusBadGateway, "the Dispatcher could not make the Execution's token at SolidTrace")
	default:
		writeJSON(w, http.StatusOK, tok)
	}
}

func (d *Dispatcher) revokeTokens(executionID string) {
	tokens, err := d.store.tokensToRevoke(executionID)
	if err != nil {
		d.log.Error("could not read an Execution's tokens", "execution", executionID, "error", err)
		return
	}
	for _, t := range tokens {
		parent := d.children
		var err error
		if t.ofStarter {
			parent, err = d.starterChildren(t.runID)
		}
		switch {
		case errors.Is(err, errNotFound):
		case err != nil:
			d.log.Warn("could not open a person's sign-in token; the child token stops at its expiry",
				"execution", executionID, "token", t.id, "error", err)
			continue
		default:
			if err := parent.revoke(context.Background(), t.id); err != nil {
				d.log.Warn("could not revoke a child token; it stops at its expiry", "execution", executionID,
					"token", t.id, "error", err)
				continue
			}
		}
		if err := d.store.tokenRevoked(t.id, d.now()); err != nil {
			d.log.Error("could not keep a token's revocation", "token", t.id, "error", err)
		}
	}
}

func (s *store) runSessions(runID string) (ids []string, current string, err error) {
	if err := s.db.QueryRow(`SELECT session_id FROM runs WHERE id = ?`, runID).Scan(&current); err != nil {
		return nil, "", err
	}
	ids, err = sessionsIn(context.Background(), s.db, runID)
	return ids, current, err
}

// sessionsIn gives the ids of the Run's Agent sessions, oldest first.
func sessionsIn(ctx context.Context, q contextQuerier, runID string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT session_id FROM run_sessions WHERE run_id = ? ORDER BY added_at, rowid`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *store) runningSince(executionID string) (time.Time, error) {
	var started sql.NullInt64
	var state string
	if err := s.db.QueryRow(`SELECT state, started_at FROM executions WHERE id = ?`, executionID).
		Scan(&state, &started); err != nil {
		return time.Time{}, err
	}
	if state != dispatcherapi.ExecutionRunning || !started.Valid {
		return time.Time{}, errEnded
	}
	return time.UnixMicro(started.Int64).UTC(), nil
}

func (s *store) addRunSession(executionID, sessionID string, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var runID, state string
	if err := tx.QueryRow(`SELECT run_id, state FROM executions WHERE id = ?`, executionID).Scan(&runID, &state); err != nil {
		return err
	}
	if state != dispatcherapi.ExecutionRunning {
		return errEnded
	}
	var owner string
	err = tx.QueryRow(`SELECT run_id FROM run_sessions WHERE session_id = ?`, sessionID).Scan(&owner)
	switch {
	case err == nil && owner != runID:
		return errOtherRun
	case err == nil:
		return nil
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	var count int
	if err := tx.QueryRow(`SELECT count(*) FROM run_sessions WHERE run_id = ?`, runID).Scan(&count); err != nil {
		return err
	}
	if count >= maxRunSessions {
		return errTooManySessions
	}
	if _, err := tx.Exec(`INSERT INTO run_sessions (session_id, run_id, added_at) VALUES (?, ?, ?)`,
		sessionID, runID, at.UnixMicro()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *store) newCurrentSession(executionID string, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var runID, state string
	if err := tx.QueryRow(`SELECT run_id, state FROM executions WHERE id = ?`, executionID).Scan(&runID, &state); err != nil {
		return err
	}
	if state != dispatcherapi.ExecutionRunning {
		return errEnded
	}
	var count int
	if err := tx.QueryRow(`SELECT count(*) FROM run_sessions WHERE run_id = ?`, runID).Scan(&count); err != nil {
		return err
	}
	if count >= maxRunSessions {
		return errTooManySessions
	}
	id := newSessionID()
	if _, err := tx.Exec(`INSERT INTO run_sessions (session_id, run_id, added_at) VALUES (?, ?, ?)`,
		id, runID, at.UnixMicro()); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE runs SET session_id = ? WHERE id = ?`, id, runID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *store) addExecutionToken(executionID, id string, expires time.Time, ofStarter bool) error {
	res, err := s.db.Exec(`INSERT INTO execution_tokens (id, execution_id, expires_at, of_starter)
		SELECT ?, id, ?, ? FROM executions WHERE id = ? AND state = ?`, id, expires.UnixMicro(), ofStarter,
		executionID, dispatcherapi.ExecutionRunning)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errEnded
	}
	return nil
}

type executionToken struct {
	id, runID string
	ofStarter bool
}

func (s *store) tokensToRevoke(executionID string) ([]executionToken, error) {
	rows, err := s.db.Query(`SELECT t.id, e.run_id, t.of_starter FROM execution_tokens t
		JOIN executions e ON e.id = t.execution_id WHERE t.execution_id = ? AND t.revoked_at IS NULL
		ORDER BY t.rowid`, executionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tokens []executionToken
	for rows.Next() {
		var t executionToken
		if err := rows.Scan(&t.id, &t.runID, &t.ofStarter); err != nil {
			return nil, err
		}
		tokens = append(tokens, t)
	}
	return tokens, rows.Err()
}

func (s *store) runStarter(runID string) (name, organizationSlug string, err error) {
	err = s.db.QueryRow(`SELECT started_by_name, organization_slug FROM runs WHERE id = ?`, runID).
		Scan(&name, &organizationSlug)
	return name, organizationSlug, err
}

func (s *store) tokenRevoked(id string, at time.Time) error {
	_, err := s.db.Exec(`UPDATE execution_tokens SET revoked_at = ? WHERE id = ?`, at.UnixMicro(), id)
	return err
}
