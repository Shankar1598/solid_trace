package auth

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	apiTokenPrefix    = "st_"
	accessTokenPrefix = "sto_"
)

const FactoryResourcePath = "/factory"

var scopeResourcePaths = map[string]string{
	"mcp":               "/mcp",
	"mcp:read":          "/mcp",
	"sessions:write":    FactoryResourcePath,
	"sessions:read":     FactoryResourcePath,
	"sessions:download": FactoryResourcePath,
	"run_events:write":  FactoryResourcePath,
	"factory":           FactoryResourcePath,
	"issues:comment":    FactoryResourcePath,
	"tokens:create":     FactoryResourcePath,
}

type Token struct {
	Kind             string
	ID               int64
	UserID           int64
	Organization     Organization
	Scopes           []string
	AgentSessionIDs  []string
	Child            bool
	ExpiresAt        *time.Time
	TwoFactorMissing bool
	Admin            bool
}

type Organization struct {
	ID            int64
	Name          string
	Slug          string
	DispatcherURL string
}

func (t Token) Has(name string) bool {
	for _, scope := range t.Scopes {
		if scope == name {
			return true
		}
	}
	return false
}

type Tokens struct {
	db *sql.DB
}

func NewTokens(sqlitePath string) (*Tokens, error) {
	db, err := sql.Open("sqlite3", sqlitePath+"?mode=ro")
	if err != nil {
		return nil, err
	}
	return &Tokens{db: db}, nil
}

func (t *Tokens) Close() error {
	return t.db.Close()
}

func (t *Tokens) Check(secret string, now time.Time) (token Token, ok bool, err error) {
	switch {
	case strings.HasPrefix(secret, accessTokenPrefix):
		return t.checkAccessToken(secret, now)
	case strings.HasPrefix(secret, apiTokenPrefix):
		return t.checkAPIToken(secret, now)
	}
	return Token{}, false, nil
}

// The SQLite driver does not turn Rails' datetime(6) columns into a time.Time.
func railsTime(value sql.NullString) (*time.Time, error) {
	if !value.Valid {
		return nil, nil
	}
	for _, layout := range []string{"2006-01-02 15:04:05.999999999", time.RFC3339Nano, "2006-01-02 15:04:05.999999999-07:00"} {
		if at, err := time.ParseInLocation(layout, value.String, time.UTC); err == nil {
			return &at, nil
		}
	}
	return nil, fmt.Errorf("%q is not a datetime", value.String)
}

func digest(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func (t *Tokens) checkAPIToken(secret string, now time.Time) (Token, bool, error) {
	var (
		organizationID    sql.NullInt64
		scopesJSON        string
		sessionIDsJSON    sql.NullString
		expiresText       sql.NullString
		parentID          sql.NullInt64
		parentFound       sql.NullInt64
		parentExpiresText sql.NullString
	)
	token := Token{Kind: "api_token"}
	err := t.db.QueryRow(`
		SELECT t.id, t.user_id, t.organization_id, t.scopes, t.agent_session_ids, t.expires_at, t.parent_id, p.id, p.expires_at
		FROM api_tokens t LEFT JOIN api_tokens p ON p.id = t.parent_id
		WHERE t.token_digest = ?`,
		digest(secret),
	).Scan(&token.ID, &token.UserID, &organizationID, &scopesJSON, &sessionIDsJSON, &expiresText,
		&parentID, &parentFound, &parentExpiresText)
	if err == sql.ErrNoRows {
		return Token{}, false, nil
	}
	if err != nil {
		return Token{}, false, err
	}
	expiresAt, err := railsTime(expiresText)
	if err != nil {
		return Token{}, false, fmt.Errorf("expiry of API token %d: %w", token.ID, err)
	}
	if expiresAt != nil && !expiresAt.After(now) {
		return Token{}, false, nil
	}
	if parentID.Valid {
		if !parentFound.Valid {
			return Token{}, false, nil
		}
		parentExpiresAt, err := railsTime(parentExpiresText)
		if err != nil {
			return Token{}, false, fmt.Errorf("expiry of the parent of API token %d: %w", token.ID, err)
		}
		if parentExpiresAt != nil && !parentExpiresAt.After(now) {
			return Token{}, false, nil
		}
	}
	token.ExpiresAt = expiresAt
	token.Child = parentID.Valid
	if err := json.Unmarshal([]byte(scopesJSON), &token.Scopes); err != nil {
		return Token{}, false, fmt.Errorf("scopes of API token %d: %w", token.ID, err)
	}
	if sessionIDsJSON.Valid {
		if err := json.Unmarshal([]byte(sessionIDsJSON.String), &token.AgentSessionIDs); err != nil {
			return Token{}, false, fmt.Errorf("Agent session ids of API token %d: %w", token.ID, err)
		}
	}

	if !organizationID.Valid {
		if len(token.Scopes) > 0 {
			return Token{}, false, nil
		}
		token.Scopes = []string{"mcp"}
		return token, true, nil
	}
	return t.withMembership(token, organizationID.Int64)
}

func (t *Tokens) checkAccessToken(secret string, now time.Time) (Token, bool, error) {
	var (
		resource       sql.NullString
		expiresText    sql.NullString
		tokenRevoked   sql.NullString
		grantRevoked   sql.NullString
		organizationID int64
		scopesJSON     string
	)
	token := Token{Kind: "access_token"}
	err := t.db.QueryRow(`
		SELECT t.id, t.resource, t.expires_at, t.revoked_at, g.user_id, g.organization_id, g.scopes, g.revoked_at
		FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.oauth_grant_id
		WHERE t.token_digest = ? AND t.kind = 'access'`,
		digest(secret),
	).Scan(&token.ID, &resource, &expiresText, &tokenRevoked, &token.UserID, &organizationID, &scopesJSON, &grantRevoked)
	if err == sql.ErrNoRows {
		return Token{}, false, nil
	}
	if err != nil {
		return Token{}, false, err
	}
	if tokenRevoked.Valid || grantRevoked.Valid {
		return Token{}, false, nil
	}
	expiresAt, err := railsTime(expiresText)
	if err != nil {
		return Token{}, false, fmt.Errorf("expiry of access token %d: %w", token.ID, err)
	}
	if expiresAt == nil || !expiresAt.After(now) {
		return Token{}, false, nil
	}
	token.ExpiresAt = expiresAt

	var granted []string
	if err := json.Unmarshal([]byte(scopesJSON), &granted); err != nil {
		return Token{}, false, fmt.Errorf("scopes of the Grant of access token %d: %w", token.ID, err)
	}
	// A token gets only its Grant's Scopes for its own resource (RFC 8707).
	path, ok := resourcePath(resource.String)
	if !ok {
		return Token{}, false, nil
	}
	token.Scopes = []string{}
	for _, name := range granted {
		if scopeResourcePaths[name] == path {
			token.Scopes = append(token.Scopes, name)
		}
	}
	return t.withMembership(token, organizationID)
}

func resourcePath(resource string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(resource))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", false
	}
	return strings.TrimRight(parsed.Path, "/"), true
}

func (t *Tokens) withMembership(token Token, organizationID int64) (Token, bool, error) {
	var requireTwoFactor, twoFactor bool
	err := t.db.QueryRow(`
		SELECT o.id, COALESCE(o.name, ''), COALESCE(o.slug, ''), COALESCE(o.dispatcher_url, ''), o.require_two_factor,
			u.authenticator_confirmed_at IS NOT NULL OR EXISTS (SELECT 1 FROM passkeys p WHERE p.user_id = u.id),
			m.role = 1
		FROM organizations_users m
		JOIN organizations o ON o.id = m.organization_id
		JOIN users u ON u.id = m.user_id
		WHERE m.user_id = ? AND m.organization_id = ? AND m.discarded_at IS NULL`,
		token.UserID, organizationID,
	).Scan(&token.Organization.ID, &token.Organization.Name, &token.Organization.Slug, &token.Organization.DispatcherURL,
		&requireTwoFactor, &twoFactor, &token.Admin)
	if err == sql.ErrNoRows {
		return Token{}, false, nil
	}
	if err != nil {
		return Token{}, false, err
	}
	token.TwoFactorMissing = requireTwoFactor && !twoFactor
	return token, true, nil
}
