package dispatcher

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/solidtrace/cli/dispatcherapi"
)

const starterHasNoForgeToken = "the person who started the dev environment has no Personal Bitbucket token: " +
	"set your Personal Bitbucket token in Settings first (Console, Settings → Get started)"

var errStarterHasNoForgeToken = errors.New(starterHasNoForgeToken)

const maxCommitName = 256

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

// environmentBranch is the branch of a dev environment: dev/<name>, with
// <name> the local part of the starter's email in lowercase, with only
// a-z, 0-9, ".", "_" and "-". The email is unique in the Organization, and
// a first name is not. The name has no "..", no "." at its start or end and
// no ".lock" at its end, because git refuses such a branch. When no name is
// left, the branch is the Run's branch.
func environmentBranch(email, runID string) string {
	local := strings.ToLower(email)
	if at := strings.LastIndexByte(local, '@'); at >= 0 {
		local = local[:at]
	}
	name := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
			return r
		}
		return -1
	}, local)
	for strings.Contains(name, "..") {
		name = strings.ReplaceAll(name, "..", ".")
	}
	name = strings.Trim(strings.TrimSuffix(strings.Trim(name, "."), ".lock"), ".")
	if name == "" {
		return dispatcherapi.RunBranch(runID)
	}
	return "dev/" + name
}

func (s *store) setStarterCommitter(organizationID, personID string, c dispatcherapi.Committer) (bool, error) {
	result, err := s.db.Exec(`INSERT INTO person_committers (organization_id, person_id, name, email)
		SELECT organization_id, person_id, ?, ? FROM person_forge_tokens WHERE organization_id = ? AND person_id = ?
		ON CONFLICT (organization_id, person_id) DO UPDATE SET name = excluded.name, email = excluded.email`,
		c.Name, c.Email, organizationID, personID)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *store) starterCommitter(runID string) (dispatcherapi.Committer, error) {
	var c dispatcherapi.Committer
	err := s.db.QueryRow(`SELECT c.name, c.email
		FROM runs r JOIN person_committers c ON c.organization_id = r.organization_id AND c.person_id = r.started_by_id
		WHERE r.id = ? AND r.started_by_kind = ''`, runID).Scan(&c.Name, &c.Email)
	return c, err
}
