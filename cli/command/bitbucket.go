package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// bitbucketUserURL is the Bitbucket Cloud API call that checks an email and
// a token.
const bitbucketUserURL = "https://api.bitbucket.org/2.0/user"

// bitbucketTokenHelp tells the person where to make the token.
const bitbucketTokenHelp = `open-pr and update-pr need a Bitbucket API token on bitbucket.org. To make one:
  1. Open https://id.atlassian.com/manage-profile/security/api-tokens
     (id.atlassian.com → Security → API tokens).
  2. Click "Create API token with scopes". Give the token a name, and set
     its expiry date to one year from today (the maximum).
  3. Select the app Bitbucket.
  4. Select 4 scopes. In the scope search, type each word, and select the
     scopes that it shows:
       read:user        → read:user:bitbucket
       read:repository  → read:repository:bitbucket
       pullrequest      → read:pullrequest:bitbucket and
                          write:pullrequest:bitbucket
     Do not select an admin scope or a delete scope.
  5. Create the token, and copy it.
The email is the email of the Atlassian account that made the token.
When the token expires, run solidtrace bitbucket login again.

`

// Terminal is the person's terminal (/dev/tty), for a value that must not
// go through stdin, a file or an agent.
type Terminal interface {
	io.Writer
	// ReadLine reads one line, with no echo when hidden is true. It
	// returns when ctx stops.
	ReadLine(ctx context.Context, hidden bool) (string, error)
	Close() error
}

func bitbucket(ctx context.Context, args []string, env Env) int {
	if len(args) != 1 || args[0] != "login" {
		return wrongCall(env, "bitbucket")
	}
	var term Terminal
	var err error
	if env.OpenTerminal != nil {
		term, err = env.OpenTerminal()
	}
	if env.OpenTerminal == nil || err != nil {
		fmt.Fprintln(env.Stderr, "solidtrace bitbucket login: no terminal. Run it in a terminal: solidtrace bitbucket login")
		return 1
	}
	defer term.Close()
	if env.ClaudeProjectsDir == "" {
		fmt.Fprintln(env.Stderr, "solidtrace bitbucket login: no home directory: set CLAUDE_CONFIG_DIR")
		return 1
	}
	settings := filepath.Join(filepath.Dir(env.ClaudeProjectsDir), "settings.json")

	fmt.Fprint(term, bitbucketTokenHelp)
	fmt.Fprint(term, "Email: ")
	email, err := term.ReadLine(ctx, false)
	if err != nil {
		return bitbucketFail(env, err)
	}
	fmt.Fprint(term, "API token (hidden): ")
	token, err := term.ReadLine(ctx, true)
	if err != nil {
		return bitbucketFail(env, err)
	}
	email, token = strings.TrimSpace(email), strings.TrimSpace(token)
	if email == "" || token == "" {
		return bitbucketFail(env, errors.New("the email and the token are necessary"))
	}

	name, err := bitbucketUser(ctx, env, email, token)
	if err != nil {
		return bitbucketFail(env, err)
	}
	if err := setEnv(settings, [][2]string{{"BITBUCKET_EMAIL", email}, {"BITBUCKET_TOKEN", token}}); err != nil {
		return bitbucketFail(env, err)
	}
	fmt.Fprintf(term, "Bitbucket accepted the token of %s. BITBUCKET_EMAIL and BITBUCKET_TOKEN are in env of %s. New Claude Code sessions use them.\n", name, settings)
	return 0
}

func bitbucketFail(env Env, err error) int {
	fmt.Fprintf(env.Stderr, "solidtrace bitbucket login: %v\n", err)
	return 1
}

// bitbucketUser checks the email and the token with Bitbucket, and returns
// the account's display name. An error never holds the token.
func bitbucketUser(ctx context.Context, env Env, email, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, bitbucketUserURL, nil)
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(email, token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "solidtrace/"+env.Version)
	resp, err := env.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("could not reach Bitbucket: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return "", fmt.Errorf("Bitbucket refused the email and the token (HTTP %d). The email must be the email of the Atlassian account that made the token, and the token must have the scope read:user:bitbucket. Nothing is saved", resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return "", fmt.Errorf("Bitbucket answered HTTP %d. Nothing is saved. Try again later", resp.StatusCode)
	}
	var user struct {
		DisplayName string `json:"display_name"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&user)
	if user.DisplayName == "" {
		user.DisplayName = email
	}
	return user.DisplayName, nil
}

// member is one key of a JSON object, with its value as it is in the file.
type member struct {
	key   string
	value json.RawMessage
}

// setEnv sets each name to its value in the env object of the Claude Code
// settings file at path. It keeps the other keys and their order. The file
// then holds a token, so only its owner can read it: 0600 for a new file,
// and the old mode with no access for the group and others. It writes a temporary file and
// renames it, so a stop leaves the old file or the new file.
func setEnv(path string, vars [][2]string) error {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	mode := os.FileMode(0o600)
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		mode = info.Mode().Perm() &^ 0o077
	case errors.Is(err, os.ErrNotExist):
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
	default:
		return err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		data = []byte("{}")
	}
	settings, err := readObject(data)
	if err != nil {
		return fmt.Errorf("%s is not a JSON object (%v). Correct it, then run this command again. Nothing is saved", path, err)
	}
	envObject := []member{}
	for _, m := range settings {
		if m.key == "env" {
			if envObject, err = readObject(m.value); err != nil {
				return fmt.Errorf("env in %s is not a JSON object. Correct it, then run this command again. Nothing is saved", path)
			}
		}
	}
	for _, v := range vars {
		value, _ := json.Marshal(v[1])
		envObject = setMember(envObject, v[0], value)
	}
	settings = setMember(settings, "env", writeObject(envObject))
	var out bytes.Buffer
	if err := json.Indent(&out, writeObject(settings), "", "  "); err != nil {
		return err
	}
	out.WriteByte('\n')

	tmp, err := os.CreateTemp(filepath.Dir(path), ".settings-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(out.Bytes()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// readObject reads a JSON object, with its keys in the order of the text.
func readObject(data []byte) ([]member, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil {
		return nil, err
	} else if tok != json.Delim('{') {
		return nil, errors.New("not an object")
	}
	members := []member{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		members = append(members, member{key: tok.(string), value: value})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("text after the object")
	}
	return members, nil
}

// setMember sets key to value: in its place when the object has the key,
// else at the end.
func setMember(members []member, key string, value json.RawMessage) []member {
	for i, m := range members {
		if m.key == key {
			members[i].value = value
			return members
		}
	}
	return append(members, member{key: key, value: value})
}

// writeObject writes members as one JSON object, in their order.
func writeObject(members []member) json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range members {
		if i > 0 {
			b.WriteByte(',')
		}
		key, _ := json.Marshal(m.key)
		b.Write(key)
		b.WriteByte(':')
		b.Write(m.value)
	}
	b.WriteByte('}')
	return b.Bytes()
}
