package dispatcher

import (
	"bytes"
	"maps"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

func setTestRunSecret(t *testing.T, s *store, organizationID, projectID, name, value string) {
	t.Helper()
	secret := dispatcherapi.RunSecret{Name: name, SetBy: dispatcherapi.Person{ID: "1", Name: "dana@example.com"},
		SetAt: time.Now().UTC()}
	if err := s.setRunSecret(organizationID, projectID, secret, value); err != nil {
		t.Fatal(err)
	}
}

// A Run secret is sealed in the database. It opens after a restart for
// its own Organization, Project and name only: a sealed value that is
// copied to the row of another Organization, Project or name does not
// open.
func TestARunSecretIsSealedAndOpensOnlyForItsOrganizationProjectAndName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.sqlite3")
	s := testStore(t, path)
	setTestRunSecret(t, s, "7", "42", "LINEAR_TOKEN", "lin_api_shop-secret")
	setTestRunSecret(t, s, "7", "42", "NOTION_TOKEN", "ntn_shop-secret")
	setTestRunSecret(t, s, "7", "43", "LINEAR_TOKEN", "lin_api_cart-secret")
	setTestRunSecret(t, s, "8", "42", "LINEAR_TOKEN", "lin_api_other-org-secret")
	var sealed []byte
	if err := s.db.QueryRow(`SELECT value FROM run_secrets WHERE project_id = '42' AND name = 'LINEAR_TOKEN'`).
		Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("shop-secret")) {
		t.Fatal("the database holds the value in plain text")
	}
	s.close()

	s = testStore(t, path)
	got, err := s.openRunSecrets("7", "42", []string{"LINEAR_TOKEN", "NOTION_TOKEN", "SENTRY_TOKEN"})
	want := map[string]string{"LINEAR_TOKEN": "lin_api_shop-secret", "NOTION_TOKEN": "ntn_shop-secret"}
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("the shop's secrets after a restart: %v %v, want %v and no SENTRY_TOKEN", got, err, want)
	}

	for _, row := range []struct{ about, organizationID, projectID, name string }{
		{"another Organization's row", "8", "42", "LINEAR_TOKEN"},
		{"another Project's row", "7", "43", "LINEAR_TOKEN"},
		{"another name's row", "7", "42", "NOTION_TOKEN"},
	} {
		if _, err := s.db.Exec(`UPDATE run_secrets SET value = ? WHERE organization_id = ? AND project_id = ? AND name = ?`,
			sealed, row.organizationID, row.projectID, row.name); err != nil {
			t.Fatal(err)
		}
		got, err := s.openRunSecrets(row.organizationID, row.projectID, []string{row.name})
		if err == nil || len(got) != 0 {
			t.Errorf("the shop's sealed LINEAR_TOKEN in %s opened: %v", row.about, got)
		}
		if err != nil && strings.Contains(err.Error(), "shop-secret") {
			t.Errorf("the error holds the value: %v", err)
		}
	}
}

// A set of a name that the Project has replaces its value, and a delete
// removes it.
func TestASetReplacesARunSecretAndADeleteRemovesIt(t *testing.T) {
	s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
	setTestRunSecret(t, s, "7", "42", "LINEAR_TOKEN", "old-value")
	setTestRunSecret(t, s, "7", "42", "LINEAR_TOKEN", "new-value")
	if got, _ := s.openRunSecrets("7", "42", []string{"LINEAR_TOKEN"}); got["LINEAR_TOKEN"] != "new-value" {
		t.Errorf("after a second set: %v, want new-value", got)
	}
	if err := s.deleteRunSecret("7", "42", "LINEAR_TOKEN"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.openRunSecrets("7", "42", []string{"LINEAR_TOKEN"}); err != nil || len(got) != 0 {
		t.Errorf("after the delete: %v %v, want none", got, err)
	}
	if err := s.deleteRunSecret("7", "42", "LINEAR_TOKEN"); err != errNotFound {
		t.Errorf("a second delete: %v, want not found", err)
	}
}
