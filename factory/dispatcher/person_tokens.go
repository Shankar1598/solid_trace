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

const noPersonForgeToken = "a dev environment clones and saves with your Personal Bitbucket token, and you have none: " +
	"set your Personal Bitbucket token in Settings first (Console, Settings → Account)"

const starterHasNoForgeToken = "the person who started the dev environment has no Personal Bitbucket token: " +
	"set your Personal Bitbucket token in Settings first (Console, Settings → Account)"

var errStarterHasNoForgeToken = errors.New(starterHasNoForgeToken)

const maxCommitName = 256

// personTokenKind is a kind of token that each person sets for their own
// dev environments. The Dispatcher keeps one of each kind for each person
// of an Organization, sealed, and gives it only to the dev environments that
// the person starts.
type personTokenKind struct {
	// name is the token's name in the answers and the log.
	name string
	// table has the token of each person, and purpose seals it.
	table, purpose string
	// copyAgain tells where to get a token again after a set that is not
	// valid.
	copyAgain string
	// committer: the table also keeps the name and the email of the
	// person's commits.
	committer bool
}

var (
	forgeToken = personTokenKind{name: "Personal Bitbucket token", table: "person_forge_tokens",
		purpose: "person forge token", copyAgain: "copy it again from your Atlassian account", committer: true}
	claudeToken = personTokenKind{name: "Personal Claude token", table: "person_claude_tokens",
		purpose: "person claude token", copyAgain: "paste only the token that claude setup-token prints"}
)

func (k personTokenKind) purposeOf(organizationID, personID string) string {
	return k.purpose + " " + organizationID + "/" + personID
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
		name = strings.ToValidUTF8(name[:maxCommitName], "")
	}
	if name = strings.TrimSpace(name); name == "" {
		return email
	}
	return name
}

func (p person) committer() dispatcherapi.Committer {
	return dispatcherapi.Committer{Name: commitName(p.name, p.email), Email: p.email}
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
		// git's credential helper and the shell file read the token as one line.
		if problem := checkLineToken(token, "a "+k.name+" is necessary ("+atMostMaxToken+")",
			"a "+k.name+" is printable ASCII with no space: "+k.copyAgain); problem != "" {
			writeProblem(w, http.StatusBadRequest, problem)
			return
		}
		if err := d.store.setPersonToken(k, p.organization.id, p.id, token, p.committer(), d.now().UTC()); err != nil {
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

// setPersonToken keeps the person's token of the kind k, and c when the
// kind keeps the committer.
func (s *store) setPersonToken(k personTokenKind, organizationID, personID, token string, c dispatcherapi.Committer,
	at time.Time) error {
	columns, values, update := "", "", ""
	args := []any{organizationID, personID, s.sealer.seal(k.purposeOf(organizationID, personID), []byte(token)),
		at.UnixMicro()}
	if k.committer {
		columns, values = ", commit_name, commit_email", ", ?, ?"
		update = ", commit_name = excluded.commit_name, commit_email = excluded.commit_email"
		args = append(args, c.Name, c.Email)
	}
	_, err := s.db.Exec(`INSERT INTO `+k.table+` (organization_id, person_id, token, set_at`+columns+`)
		VALUES (?, ?, ?, ?`+values+`) ON CONFLICT (organization_id, person_id) DO UPDATE SET token = excluded.token,
		set_at = excluded.set_at`+update, args...)
	return err
}

func (s *store) setStarterCommitter(organizationID, personID string, c dispatcherapi.Committer) (bool, error) {
	result, err := s.db.Exec(`UPDATE person_forge_tokens SET commit_name = ?, commit_email = ?
		WHERE organization_id = ? AND person_id = ?`, c.Name, c.Email, organizationID, personID)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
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

type personToken struct {
	token     string
	committer dispatcherapi.Committer
}

// starterToken is the token of the kind k of the person who started the
// Run, with the committer when the kind keeps it. A Run that no person
// started, such as a scheduled Run, has none (errNotFound).
func (s *store) starterToken(k personTokenKind, runID string) (personToken, error) {
	var organizationID, personID string
	var sealed []byte
	var t personToken
	columns, into := "", []any{&organizationID, &personID, &sealed}
	if k.committer {
		columns = ", p.commit_name, p.commit_email"
		into = append(into, &t.committer.Name, &t.committer.Email)
	}
	err := s.db.QueryRow(`SELECT p.organization_id, p.person_id, p.token`+columns+`
		FROM runs r JOIN `+k.table+` p ON p.organization_id = r.organization_id AND p.person_id = r.started_by_id
		WHERE r.id = ? AND r.started_by_kind = ''`, runID).Scan(into...)
	if errors.Is(err, sql.ErrNoRows) {
		return t, errNotFound
	}
	if err != nil {
		return t, err
	}
	token, err := s.sealer.open(k.purposeOf(organizationID, personID), sealed)
	if err != nil {
		return t, errors.New("the person's " + k.name + " does not open with the Dispatcher's key")
	}
	t.token = string(token)
	return t, nil
}
