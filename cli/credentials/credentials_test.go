package credentials_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/solidtrace/cli/credentials"
)

func signIn(slug string) credentials.Credentials {
	return credentials.Credentials{InstanceURL: "https://" + slug + ".example.com", RefreshToken: "str_" + slug,
		Organization: &credentials.Organization{Name: strings.ToUpper(slug), Slug: slug}}
}

func TestAFileOfOneSignInIsReadAsTheDefaultAndTheNextSaveKeepsIt(t *testing.T) {
	store := credentials.Store{Dir: t.TempDir()}
	older, _ := json.Marshal(signIn("acme"))
	if err := os.WriteFile(store.Path(), older, 0o600); err != nil {
		t.Fatal(err)
	}

	if c, err := store.Load(); err != nil || c.RefreshToken != "str_acme" {
		t.Fatalf("Load of the older file: %+v, %v; want the acme sign-in", c, err)
	}
	if err := store.Save(signIn("globex")); err != nil {
		t.Fatal(err)
	}

	var saved map[string]json.RawMessage
	data, _ := os.ReadFile(store.Path())
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if _, older := saved["refresh_token"]; older || len(saved) != 2 {
		t.Errorf("the saved file is not a default and a map of sign-ins:\n%s", data)
	}
	f, err := store.Read()
	if err != nil || f.Default != "acme" || strings.Join(f.Slugs(), " ") != "acme globex" {
		t.Fatalf("Read: %+v, %v; want acme and globex, with acme as the default", f, err)
	}
	if c, err := (credentials.Store{Dir: store.Dir, Org: "globex"}).Load(); err != nil || c.RefreshToken != "str_globex" {
		t.Errorf("Load of globex: %+v, %v", c, err)
	}
}

func TestTheFirstSignInIsTheDefaultUntilAnotherIsMadeTheDefault(t *testing.T) {
	f := credentials.File{SignIns: map[string]credentials.Credentials{}}
	f.Put(signIn("globex"), false)
	f.Put(signIn("acme"), false)
	if f.Default != "globex" {
		t.Errorf("default %q after two sign-ins, want the first, globex", f.Default)
	}
	again := signIn("acme")
	again.RefreshToken = "str_new"
	f.Put(again, true)
	if f.Default != "acme" || len(f.SignIns) != 2 || f.SignIns["acme"].RefreshToken != "str_new" {
		t.Errorf("after a new acme sign-in as the default: %+v", f)
	}
}

func TestRemovingTheDefaultSignInMakesTheFirstOtherOneTheDefault(t *testing.T) {
	f := credentials.File{SignIns: map[string]credentials.Credentials{}}
	for _, slug := range []string{"initech", "globex", "acme"} {
		f.Put(signIn(slug), false)
	}
	f.Remove("initech")
	if f.Default != "acme" {
		t.Errorf("default %q, want acme", f.Default)
	}
	f.Remove("globex")
	f.Remove("acme")
	if _, err := f.SignIn(""); f.Default != "" || !errors.Is(err, credentials.ErrNotSignedIn) {
		t.Errorf("with no sign-in: default %q, %v; want no default and ErrNotSignedIn", f.Default, err)
	}
}

func TestRemovingTheDefaultSignInMakesTheFirstOtherSignedInOneTheDefault(t *testing.T) {
	var f credentials.File
	for _, slug := range []string{"initech", "acme", "globex"} {
		c := signIn(slug)
		if slug == "acme" {
			c.RefreshToken = ""
		}
		f.Put(c, false)
	}
	f.Remove("initech")
	if f.Default != "globex" {
		t.Errorf("default %q, want globex: acme comes first, but it is signed out", f.Default)
	}
	f.Remove("globex")
	if f.Default != "acme" {
		t.Errorf("default %q, want acme: with no other sign-in signed in, the first one", f.Default)
	}
}

func TestAnOrganizationWithNoSignInGivesAnErrorThatNamesTheSignIns(t *testing.T) {
	dir := t.TempDir()
	for _, slug := range []string{"acme", "globex"} {
		if err := (credentials.Store{Dir: dir}).Save(signIn(slug)); err != nil {
			t.Fatal(err)
		}
	}
	_, err := credentials.Store{Dir: dir, Org: "initech"}.Load()
	want := "this machine has no sign-in to the Organization initech. Its sign-ins are for acme, globex. " +
		"Run 'solidtrace login <Console URL>' to sign in to initech"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v\nwant %s", err, want)
	}
}

func TestNoFileIsNoSignIn(t *testing.T) {
	_, err := credentials.Store{Dir: filepath.Join(t.TempDir(), "solidtrace")}.Load()
	if !errors.Is(err, credentials.ErrNotSignedIn) {
		t.Errorf("err = %v, want ErrNotSignedIn", err)
	}
}

func TestAFileOverOneMiBThatOtherUsersCanWriteIsNotReadForItsSignIns(t *testing.T) {
	store := credentials.Store{Dir: t.TempDir()}
	data := `{"default":"acme","sign_ins":{"acme":{"person":"` + strings.Repeat("x", 2<<20) + `"}}}`
	if err := os.WriteFile(store.Path(), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(store.Path(), 0o666); err != nil {
		t.Fatal(err)
	}
	_, err := store.Read()
	invalid, ok := errors.AsType[*credentials.InvalidFileError](err)
	if !ok || invalid.Readable || !invalid.Exposed {
		t.Errorf("err = %#v, want an InvalidFileError that is exposed and not readable", err)
	}
}

func TestPutOnAZeroFileKeepsTheSignInAsTheDefault(t *testing.T) {
	var f credentials.File
	f.Put(signIn("acme"), false)
	if c, err := f.SignIn(""); err != nil || f.Default != "acme" || c.RefreshToken != "str_acme" {
		t.Errorf("after Put on a zero File: %+v, %+v, %v; want acme as the default", f, c, err)
	}
}

func TestASignInWithNoOrganizationIsReplacedByTheNextSignIn(t *testing.T) {
	store := credentials.Store{Dir: t.TempDir()}
	older := signIn("acme")
	older.Organization = nil
	data, _ := json.Marshal(older)
	if err := os.WriteFile(store.Path(), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := store.Load(); err != nil || c.RefreshToken != "str_acme" {
		t.Fatalf("Load of the older file: %+v, %v; want its sign-in", c, err)
	}

	if err := store.Save(signIn("globex")); err != nil {
		t.Fatal(err)
	}
	f, err := store.Read()
	if err != nil || f.Default != "globex" || strings.Join(f.Slugs(), " ") != "globex" {
		t.Errorf("Read after the next sign-in: %+v, %v; want globex only, as the default", f, err)
	}
}

func TestOthersGivesTheSignedInOrganizationsButTheDefaultInSlugOrder(t *testing.T) {
	var f credentials.File
	for _, slug := range []string{"acme", "initech", "globex"} {
		f.Put(signIn(slug), false)
	}
	signedOut := signIn("umbrella")
	signedOut.RefreshToken = ""
	f.Put(signedOut, false)
	if got := strings.Join(f.Others(), " "); got != "globex initech" {
		t.Errorf("Others = %q, want \"globex initech\"", got)
	}
}
