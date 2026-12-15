// Package credentials keeps the CLI's sign-ins, one for each Organization:
// the instance, the ingest URL and the OAuth tokens, in one file that only
// the person's own user can read and write (mode 0600, in a directory with
// mode 0700).
//
// A refresh token works once, so two processes must not refresh with the
// same one: Lock gives one process at a time the right to refresh, and a
// Save replaces the file in one step (a rename), so a reader never sees
// half a file and the old refresh token is never kept beside the new one.
package credentials

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// FileName is the name of the file in the config directory.
const FileName = "credentials.json"

const lockName = "credentials.lock"

// maxFileSize is the most of the file that Read reads. A larger file is not
// valid.
const maxFileSize = 1 << 20

// ErrNotSignedIn is the error of Load when there is no sign-in.
var ErrNotSignedIn = errors.New("not signed in: run 'solidtrace login <Console URL>'")

// Organization is the Organization that the tokens act in.
type Organization struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// Credentials is one sign-in.
type Credentials struct {
	// InstanceURL is the Console URL, the OAuth issuer.
	InstanceURL string `json:"instance_url"`
	// IngestURL is where the agent ingest API is.
	IngestURL     string `json:"ingest_url"`
	TokenEndpoint string `json:"token_endpoint"`
	ClientID      string `json:"client_id"`
	// Resource is the resource that the tokens are for.
	Resource             string        `json:"resource"`
	Scope                string        `json:"scope,omitempty"`
	AccessToken          string        `json:"access_token,omitempty"`
	AccessTokenExpiresAt time.Time     `json:"access_token_expires_at,omitzero"`
	RefreshToken         string        `json:"refresh_token,omitempty"`
	Organization         *Organization `json:"organization,omitempty"`
	Person               string        `json:"person,omitempty"`
	Fixed                bool          `json:"-"`
}

func (c Credentials) SignedIn() bool {
	return c.RefreshToken != "" || c.Fixed
}

func (c Credentials) slug() string {
	if c.Organization == nil {
		return ""
	}
	return c.Organization.Slug
}

// File is the content of the credentials file: a sign-in for each
// Organization slug, and the slug of the default sign-in.
type File struct {
	Default string                 `json:"default"`
	SignIns map[string]Credentials `json:"sign_ins"`
}

// Slugs gives the slugs of the sign-ins in order.
func (f File) Slugs() []string {
	return slices.Sorted(maps.Keys(f.SignIns))
}

// Others gives the slugs of the other signed-in Organizations: each slug
// but the default and "", in slug order.
func (f File) Others() []string {
	var others []string
	for _, slug := range f.Slugs() {
		if slug != f.Default && slug != "" && f.SignIns[slug].SignedIn() {
			others = append(others, slug)
		}
	}
	return others
}

// SignIn gives the sign-in of the Organization org, or the default sign-in
// when org is "".
func (f File) SignIn(org string) (Credentials, error) {
	c, ok := f.SignIns[cmp.Or(org, f.Default)]
	switch {
	case ok:
		return c, nil
	case org == "":
		return c, ErrNotSignedIn
	case len(f.SignIns) == 0:
		return c, fmt.Errorf("this machine has no sign-in to the Organization %s: run 'solidtrace login <Console URL>' "+
			"to sign in to it", org)
	}
	return c, fmt.Errorf("this machine has no sign-in to the Organization %s. Its sign-ins are for %s. Run "+
		"'solidtrace login <Console URL>' to sign in to %s", org, strings.Join(f.Slugs(), ", "), org)
}

// Put keeps c as the sign-in of its Organization. c becomes the default
// when makeDefault is true, or when no default sign-in is kept. A default
// sign-in with no Organization, as an older CLI kept it when it could not
// read the Organization, is replaced by c when c has an Organization.
func (f *File) Put(c Credentials, makeDefault bool) {
	if f.SignIns == nil {
		f.SignIns = map[string]Credentials{}
	}
	if f.Default == "" && c.slug() != "" {
		delete(f.SignIns, "")
		makeDefault = true
	}
	if _, ok := f.SignIns[f.Default]; makeDefault || !ok {
		f.Default = c.slug()
	}
	f.SignIns[c.slug()] = c
}

// Remove removes the sign-in of the Organization slug. When it is the
// default, the first other signed-in sign-in in slug order becomes the
// default. When no other one is signed in, the first other one does.
func (f *File) Remove(slug string) {
	delete(f.SignIns, slug)
	if f.Default != slug {
		return
	}
	f.Default = ""
	slugs := f.Slugs()
	if i := slices.IndexFunc(slugs, func(s string) bool { return f.SignIns[s].SignedIn() }); i >= 0 {
		f.Default = slugs[i]
	} else if len(slugs) > 0 {
		f.Default = slugs[0]
	}
}

// Store is the credentials file in a directory.
type Store struct {
	Dir string
	// Org is the slug of the sign-in that Load gives. "" is the default
	// sign-in.
	Org string
}

// Path is the credentials file.
func (s Store) Path() string {
	return filepath.Join(s.Dir, FileName)
}

// Load reads the sign-in of s.Org.
func (s Store) Load() (Credentials, error) {
	f, err := s.Read()
	if err != nil {
		return Credentials{}, err
	}
	return f.SignIn(s.Org)
}

// Read reads the file. It refuses a file that another user can read or
// write: the tokens act as the person. It reads a file of one sign-in, as
// an older CLI wrote it, as a File with that sign-in as the default.
func (s Store) Read() (File, error) {
	f, err := os.Open(s.Path())
	if errors.Is(err, os.ErrNotExist) {
		return File{SignIns: map[string]Credentials{}}, nil
	}
	if err != nil {
		return File{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return File{}, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFileSize))
	if err != nil {
		return File{}, fmt.Errorf("read %s: %w", s.Path(), err)
	}
	var read struct {
		File
		Credentials
	}
	decodeErr := json.NewDecoder(bytes.NewReader(data)).Decode(&read)
	file := read.File
	if decodeErr == nil && read.SignIns == nil {
		c := read.Credentials
		file = File{Default: c.slug(), SignIns: map[string]Credentials{c.slug(): c}}
	}
	if info.Mode().Perm()&0o077 != 0 {
		invalid := &InvalidFileError{text: fmt.Sprintf("%s can be read or written by other users (mode %o): remove it "+
			"and run 'solidtrace login' again", s.Path(), info.Mode().Perm()), Exposed: true}
		if decodeErr == nil {
			invalid.Slugs, invalid.Readable = file.Slugs(), true
		}
		return File{}, invalid
	}
	if decodeErr != nil {
		return File{}, &InvalidFileError{text: fmt.Sprintf("read %s: %v: run 'solidtrace login' again", s.Path(), decodeErr)}
	}
	return file, nil
}

// InvalidFileError is the error of Read when the file is not valid: it is
// not a JSON file of sign-ins, or other users can read or write it. A login
// replaces such a file. Slugs are the slugs of its sign-ins, when Readable.
// Exposed tells that other users could read or write the file.
type InvalidFileError struct {
	Slugs    []string
	Readable bool
	Exposed  bool
	text     string
}

func (e *InvalidFileError) Error() string { return e.text }

// Save keeps c as the sign-in of its Organization, in place of the file.
// The caller holds the Lock.
func (s Store) Save(c Credentials) error {
	f, err := s.Read()
	if err != nil {
		return err
	}
	f.Put(c, false)
	return s.Write(f)
}

// Write writes f in place of the file, in one step.
func (s Store) Write(f File) error {
	if err := s.makeDir(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, ".credentials-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.Path())
}

// Lock waits until this process alone holds the credentials, then returns
// the function that lets them go. It stops waiting when ctx ends.
func (s Store) Lock(ctx context.Context) (func(), error) {
	if err := s.makeDir(); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(s.Dir, lockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() {
				_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
				f.Close()
			}, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			f.Close()
			return nil, fmt.Errorf("lock %s: %w", f.Name(), err)
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (s Store) makeDir() error {
	if s.Dir == "" {
		return errors.New("no config directory")
	}
	return os.MkdirAll(s.Dir, 0o700)
}
