package dispatcher

import (
	"encoding/base64"
	"path/filepath"
	"testing"
	"time"
)

const testEncryptionKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

func testStore(t *testing.T, path string) *store {
	t.Helper()
	key, _ := base64.StdEncoding.DecodeString(testEncryptionKey)
	s, err := openStore(path, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.close() })
	addTestAccount(t, s)
	return s
}

// addTestAccount puts one subscription account in the pool of s, so that
// addExecution gives a queued Run its Execution.
func addTestAccount(t *testing.T, s *store) {
	t.Helper()
	if _, err := s.addAccount("pool-1", "sk-ant-oat01-test-pool-1", time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
}

// The Forge reads a connection's token for a Run (ticket 37): the token
// that an Admin saved comes back after a restart, for its Organization
// only. A save replaces the token and the email together: a save with no
// email makes the token an access token again.
func TestAConnectionsTokenOpensAfterARestartForItsOrganizationOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.sqlite3")
	s := testStore(t, path)
	dana := person{id: "1", email: "dana@example.com"}
	if _, err := s.saveConnection("7", "bitbucket", connection{kind: "bitbucket", token: "api-token", email: "bot@example.com"}, dana, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.close()
	s = testStore(t, path)
	want := connection{kind: "bitbucket", token: "api-token", email: "bot@example.com"}
	if c, err := s.connection("7", "bitbucket"); err != nil || c != want {
		t.Errorf("the connection is %+v, %v; want %+v", c, err, want)
	}

	if _, err := s.saveConnection("7", "bitbucket", connection{kind: "bitbucket", token: "second-token"}, dana, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.close()
	s = testStore(t, path)
	want = connection{kind: "bitbucket", token: "second-token"}
	if c, err := s.connection("7", "bitbucket"); err != nil || c != want {
		t.Errorf("the connection is %+v, %v; want %+v", c, err, want)
	}
	if _, err := s.connection("8", "bitbucket"); err != errNotFound {
		t.Errorf("another Organization's read: %v, want not found", err)
	}
}

// A sealed token that is copied to another connection's row does not
// open there.
func TestASealedTokenDoesNotOpenInAnotherRow(t *testing.T) {
	s := testStore(t, filepath.Join(t.TempDir(), "d.sqlite3"))
	dana := person{id: "1", email: "dana@example.com"}
	for _, name := range []string{"one", "two"} {
		if _, err := s.saveConnection("7", name, connection{kind: "bitbucket", token: "token-of-" + name}, dana, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`UPDATE connections SET token = (SELECT token FROM connections WHERE name = 'one')
		WHERE name = 'two'`); err != nil {
		t.Fatal(err)
	}
	if c, err := s.connection("7", "two"); err == nil {
		t.Errorf("a copied token opened as %q", c.token)
	}
}
