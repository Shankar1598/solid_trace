package dispatcher

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The person's own forge token, the Personal Bitbucket token of the
// Glossary: a Bitbucket API token of the person's Atlassian account. A
// dev environment clones, pushes and saves with the token of the person
// who started it, and commits with that person's name and email as
// SolidTrace gives them at the start, not with the forge connection's
// token as "SolidTrace Factory". A task Run never gets it: its agent can
// be steered by the text of an Issue, a Log or a ticket.
//
// A person sets, reads and clears only their own: the routes take the
// person from the request's token, and name no person. Only Console's
// own factory token (Settings → Account) sets and clears it: a token must
// not set another token, so a CLI login token, an API token and an OAuth
// token with the factory scope get 403. Each of them can read when it
// was set. No answer, log
// line, run event or error text holds the token. Only the Dispatcher
// opens it, for the task call of a dev environment's Execution.

// noPersonForgeToken is why the Dispatcher refuses a dev environment of
// a person with no forge token.
const noPersonForgeToken = "a dev environment clones and saves with your Personal Bitbucket token, and you have none: " +
	"set your Personal Bitbucket token in Settings first (Console, Settings → Account)"

// starterHasNoForgeToken ends a dev environment's Execution whose person
// cleared their forge token after the start.
const starterHasNoForgeToken = "the person who started the dev environment has no Personal Bitbucket token: " +
	"set your Personal Bitbucket token in Settings first (Console, Settings → Account)"

var errStarterHasNoForgeToken = errors.New(starterHasNoForgeToken)

// maxCommitName is the longest name of a person's commits.
const maxCommitName = 256

// personTokenPurpose is the purpose of the person's sealed token, so that
// a sealed token copied to another person's row does not open.
func personTokenPurpose(organizationID, personID string) string {
	return "person forge token " + organizationID + "/" + personID
}

// checkPersonForgeToken is why a token cannot be a forge token ("" is
// none): git's credential helper gives it on one line, so it is printable
// ASCII with no space. The text never holds the token.
func checkPersonForgeToken(token string) string {
	if token == "" || len(token) > maxToken {
		return "a Personal Bitbucket token is necessary (" + atMostMaxToken + ")"
	}
	for i := 0; i < len(token); i++ {
		if token[i] < '!' || token[i] > '~' {
			return "a Personal Bitbucket token is printable ASCII with no space: copy it again from your Atlassian account"
		}
	}
	return ""
}

// commitName is the name of a person's commits: their name with no <, >
// or control character (git refuses them, or reads them as the email),
// cut to maxCommitName bytes. A name that has nothing left is the email.
func commitName(name, email string) string {
	name = strings.Map(func(r rune) rune {
		if r == '<' || r == '>' || r == utf8.RuneError || unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	if len(name) > maxCommitName {
		// A cut in a character drops its first bytes too.
		name = strings.ToValidUTF8(name[:maxCommitName], "")
	}
	if name = strings.TrimSpace(name); name == "" {
		return email
	}
	return name
}

// committer is the git identity of the person's commits now.
func (p person) committer() dispatcherapi.Committer {
	return dispatcherapi.Committer{Name: commitName(p.name, p.email), Email: p.email}
}

// getPersonForgeToken gives the state of the person's own token.
func (d *Dispatcher) getPersonForgeToken(w http.ResponseWriter, _ *http.Request, p person) {
	d.writePersonForgeToken(w, p)
}

// notConsoleToken is why a set or a clear of the person's token with a
// token that is not Console's own is refused.
const notConsoleToken = "only Console sets and clears your Personal Bitbucket token (Console, Settings → Account): " +
	"a token must not set another token"

// setPersonForgeToken sets or replaces the person's own token.
func (d *Dispatcher) setPersonForgeToken(w http.ResponseWriter, r *http.Request, p person) {
	if !p.console {
		writeProblem(w, http.StatusForbidden, notConsoleToken)
		return
	}
	var set dispatcherapi.SetPersonForgeToken
	if !decode(w, r, &set, "the body must be a JSON object with token") {
		return
	}
	token := strings.TrimSpace(set.Token)
	if problem := checkPersonForgeToken(token); problem != "" {
		writeProblem(w, http.StatusBadRequest, problem)
		return
	}
	if err := d.store.setPersonForgeToken(p.organization.id, p.id, token, p.committer(), d.now().UTC()); err != nil {
		d.serverError(w, "save your Personal Bitbucket token", err)
		return
	}
	d.log.Info("a person set their Personal Bitbucket token", "organization", p.organization.slug, "person", p.email)
	d.writePersonForgeToken(w, p)
}

// clearPersonForgeToken removes the person's own token. A dev environment
// that runs keeps the token that its Execution got.
func (d *Dispatcher) clearPersonForgeToken(w http.ResponseWriter, _ *http.Request, p person) {
	if !p.console {
		writeProblem(w, http.StatusForbidden, notConsoleToken)
		return
	}
	if err := d.store.clearPersonForgeToken(p.organization.id, p.id); err != nil {
		d.serverError(w, "clear your Personal Bitbucket token", err)
		return
	}
	d.log.Info("a person cleared their Personal Bitbucket token", "organization", p.organization.slug, "person", p.email)
	d.writePersonForgeToken(w, p)
}

func (d *Dispatcher) writePersonForgeToken(w http.ResponseWriter, p person) {
	setAt, err := d.store.personForgeTokenSetAt(p.organization.id, p.id)
	if err != nil {
		d.serverError(w, "read your Personal Bitbucket token", err)
		return
	}
	writeJSON(w, http.StatusOK, dispatcherapi.PersonForgeToken{SetAt: setAt})
}

func (s *store) setPersonForgeToken(organizationID, personID, token string, c dispatcherapi.Committer, at time.Time) error {
	_, err := s.db.Exec(`INSERT INTO person_forge_tokens (organization_id, person_id, token, commit_name, commit_email,
		set_at) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (organization_id, person_id) DO UPDATE SET token = excluded.token,
		commit_name = excluded.commit_name, commit_email = excluded.commit_email, set_at = excluded.set_at`,
		organizationID, personID, s.sealer.seal(personTokenPurpose(organizationID, personID), []byte(token)),
		c.Name, c.Email, at.UnixMicro())
	return err
}

// setStarterCommitter keeps c as the identity of the commits of the dev
// environment that the person starts, and of the dev environments that
// they started. It is false when the person has no token.
func (s *store) setStarterCommitter(organizationID, personID string, c dispatcherapi.Committer) (bool, error) {
	result, err := s.db.Exec(`UPDATE person_forge_tokens SET commit_name = ?, commit_email = ?
		WHERE organization_id = ? AND person_id = ?`, c.Name, c.Email, organizationID, personID)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *store) clearPersonForgeToken(organizationID, personID string) error {
	_, err := s.db.Exec(`DELETE FROM person_forge_tokens WHERE organization_id = ? AND person_id = ?`,
		organizationID, personID)
	return err
}

// personForgeTokenSetAt is when the person set their token (nil: none).
func (s *store) personForgeTokenSetAt(organizationID, personID string) (*time.Time, error) {
	var setAt int64
	err := s.db.QueryRow(`SELECT set_at FROM person_forge_tokens WHERE organization_id = ? AND person_id = ?`,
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

// personForgeToken is a person's opened token, with their git identity.
type personForgeToken struct {
	token     string
	committer dispatcherapi.Committer
}

// starterForgeToken opens the token of the person who started the Run
// (errNotFound: that person has none).
func (s *store) starterForgeToken(runID string) (personForgeToken, error) {
	var organizationID, personID string
	var sealed []byte
	var t personForgeToken
	err := s.db.QueryRow(`SELECT p.organization_id, p.person_id, p.token, p.commit_name, p.commit_email
		FROM runs r JOIN person_forge_tokens p ON p.organization_id = r.organization_id AND p.person_id = r.started_by_id
		WHERE r.id = ? AND r.started_by_kind = ''`, runID).
		Scan(&organizationID, &personID, &sealed, &t.committer.Name, &t.committer.Email)
	if errors.Is(err, sql.ErrNoRows) {
		return t, errNotFound
	}
	if err != nil {
		return t, err
	}
	token, err := s.sealer.open(personTokenPurpose(organizationID, personID), sealed)
	if err != nil {
		return t, errors.New("the person's Bitbucket token does not open with the Dispatcher's key")
	}
	t.token = string(token)
	return t, nil
}
