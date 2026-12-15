package dispatcher

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

type personTokenKind struct {
	name           string
	path           string
	table, purpose string
	copyAgain      string
}

var (
	forgeToken = personTokenKind{name: "Personal Bitbucket token", path: dispatcherapi.PersonForgeTokenPath,
		table: "person_forge_tokens", purpose: "person forge token",
		copyAgain: "copy it again from your Atlassian account"}
	claudeToken = personTokenKind{name: "Personal Claude token", path: dispatcherapi.PersonClaudeTokenPath,
		table: "person_claude_tokens", purpose: "person claude token",
		copyAgain: "paste only the token that claude setup-token prints"}
	signInToken = personTokenKind{name: "Dev environment sign-in token", path: dispatcherapi.PersonSignInTokenPath,
		table: "person_sign_in_tokens", purpose: "person sign-in token",
		copyAgain: "turn Sign in my Dev environments off and on again in Console"}
)

// missingStartTokens gives the Personal tokens that a dev environment needs
// and that p has not set. When p has a Personal Bitbucket token, it also
// saves p's name and email as the committer of p's dev environments.
func (s *store) missingStartTokens(p person) ([]personTokenKind, error) {
	var missing []personTokenKind
	hasForgeToken, err := s.setStarterCommitter(p.organization.id, p.id, p.committer())
	if err != nil {
		return nil, err
	}
	if !hasForgeToken {
		missing = append(missing, forgeToken)
	}
	claudeSetAt, err := s.personTokenSetAt(claudeToken, p.organization.id, p.id)
	if err != nil {
		return nil, err
	}
	if claudeSetAt == nil {
		missing = append(missing, claudeToken)
	}
	return missing, nil
}

// noStartTokens refuses the start of a dev environment whose starter has
// not set the Personal tokens missing, and gives their Account page.
func noStartTokens(missing []personTokenKind, accountURL string) string {
	names := make([]string, len(missing))
	for i, k := range missing {
		names[i] = "your " + k.name
	}
	them := "it"
	if len(missing) > 1 {
		them = "them"
	}
	return "a dev environment needs " + strings.Join(names, " and ") + ", and you have none: set " + them +
		" in Settings first (Console, Settings → Account: " + accountURL + ")"
}

func (k personTokenKind) purposeOf(organizationID, personID string) string {
	return k.purpose + " " + organizationID + "/" + personID
}

func (d *Dispatcher) getPersonToken(k personTokenKind) personHandler {
	return func(w http.ResponseWriter, _ *http.Request, p person) {
		d.writePersonToken(w, k, p)
	}
}

func notConsoleToken(k personTokenKind) string {
	return "only Console sets and clears your " + k.name + " (Console, Settings → Account): " +
		"a token must not set another token"
}

func (d *Dispatcher) setPersonToken(k personTokenKind) personHandler {
	return func(w http.ResponseWriter, r *http.Request, p person) {
		if !p.console {
			writeProblem(w, http.StatusForbidden, notConsoleToken(k))
			return
		}
		var set dispatcherapi.SetPersonToken
		if !decode(w, r, &set, "the body must be a JSON object with token") {
			return
		}
		token := strings.TrimSpace(set.Token)
		if problem := checkLineToken(token, "a "+k.name+" is necessary ("+atMostMaxToken+")",
			"a "+k.name+" is printable ASCII with no space: "+k.copyAgain); problem != "" {
			writeProblem(w, http.StatusBadRequest, problem)
			return
		}
		if err := d.store.setPersonToken(k, p.organization.id, p.id, token, d.now().UTC()); err != nil {
			d.serverError(w, "save your "+k.name, err)
			return
		}
		d.log.Info("a person set their "+k.name, "organization", p.organization.slug, "person", p.email)
		d.writePersonToken(w, k, p)
	}
}

func (d *Dispatcher) clearPersonToken(k personTokenKind) personHandler {
	return func(w http.ResponseWriter, _ *http.Request, p person) {
		if !p.console {
			writeProblem(w, http.StatusForbidden, notConsoleToken(k))
			return
		}
		if err := d.store.clearPersonToken(k, p.organization.id, p.id); err != nil {
			d.serverError(w, "clear your "+k.name, err)
			return
		}
		d.log.Info("a person cleared their "+k.name, "organization", p.organization.slug, "person", p.email)
		d.writePersonToken(w, k, p)
	}
}

func (d *Dispatcher) writePersonToken(w http.ResponseWriter, k personTokenKind, p person) {
	setAt, err := d.store.personTokenSetAt(k, p.organization.id, p.id)
	if err != nil {
		d.serverError(w, "read your "+k.name, err)
		return
	}
	writeJSON(w, http.StatusOK, dispatcherapi.PersonToken{SetAt: setAt})
}

func (s *store) setPersonToken(k personTokenKind, organizationID, personID, token string, at time.Time) error {
	_, err := s.db.Exec(`INSERT INTO `+k.table+` (organization_id, person_id, token, set_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (organization_id, person_id) DO UPDATE SET token = excluded.token, set_at = excluded.set_at`,
		organizationID, personID, s.sealer.seal(k.purposeOf(organizationID, personID), []byte(token)), at.UnixMicro())
	return err
}

func (s *store) clearPersonToken(k personTokenKind, organizationID, personID string) error {
	_, err := s.db.Exec(`DELETE FROM `+k.table+` WHERE organization_id = ? AND person_id = ?`,
		organizationID, personID)
	return err
}

func (s *store) personTokenSetAt(k personTokenKind, organizationID, personID string) (*time.Time, error) {
	var setAt int64
	err := s.db.QueryRow(`SELECT set_at FROM `+k.table+` WHERE organization_id = ? AND person_id = ?`,
		organizationID, personID).Scan(&setAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	at := time.UnixMicro(setAt).UTC()
	return &at, nil
}

func (s *store) starterToken(k personTokenKind, runID string) (string, error) {
	var organizationID, personID string
	var sealed []byte
	err := s.db.QueryRow(`SELECT p.organization_id, p.person_id, p.token
		FROM runs r JOIN `+k.table+` p ON p.organization_id = r.organization_id AND p.person_id = r.started_by_id
		WHERE r.id = ? AND r.started_by_kind = ''`, runID).Scan(&organizationID, &personID, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errNotFound
	}
	if err != nil {
		return "", err
	}
	token, err := s.sealer.open(k.purposeOf(organizationID, personID), sealed)
	if err != nil {
		return "", errors.New("the person's " + k.name + " does not open with the Dispatcher's key")
	}
	return string(token), nil
}
