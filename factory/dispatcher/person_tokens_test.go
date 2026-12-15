package dispatcher_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
	"github.com/solidtrace/factory/internal/recorder"
)

const forgeTokenPath = dispatcherapi.Path + dispatcherapi.PersonForgeTokenPath

func tokenState(t *testing.T, p *factorytest.Person, path, method string, body any) (int, *time.Time, string) {
	t.Helper()
	a := p.ConsoleAPI(method, path, body)
	var state dispatcherapi.PersonToken
	if a.Status == http.StatusOK {
		a.JSON(t, &state)
	}
	return a.Status, state.SetAt, string(a.Body)
}

func TestAPersonSetsReadsAndClearsOnlyTheirOwnForgeToken(t *testing.T) {
	env := environmentEnv(t)
	ana, ben := env.Member("Ana"), env.Member("Ben")
	ana.SetClaudeToken("sk-ant-oat01-ana")
	const secret = "ATATT3xFfGF0-ana-secret"

	if status, setAt, body := tokenState(t, ana, forgeTokenPath, "GET", nil); status != http.StatusOK || setAt != nil {
		t.Fatalf("Ana's token before a set: %d %s, want no token", status, body)
	}
	status, setAt, body := tokenState(t, ana, forgeTokenPath, "PUT", map[string]string{"token": " " + secret + "\n"})
	if status != http.StatusOK || setAt == nil || !setAt.Equal(env.Clock.Now().UTC().Truncate(time.Microsecond)) ||
		strings.Contains(body, secret) {
		t.Fatalf("Ana's set: %d %s, want the time of the set and no token", status, body)
	}
	if _, got, body := tokenState(t, ana, forgeTokenPath, "GET", nil); got == nil || !got.Equal(*setAt) || strings.Contains(body, secret) {
		t.Errorf("Ana's token after the set: %s", body)
	}

	if _, got, body := tokenState(t, ben, forgeTokenPath, "GET", nil); got != nil {
		t.Errorf("Ben's token: %s, want none: Ana's is not his", body)
	}
	if status, got, body := tokenState(t, ben, forgeTokenPath, "DELETE", nil); status != http.StatusOK || got != nil {
		t.Errorf("Ben's clear: %d %s", status, body)
	}
	if _, got, _ := tokenState(t, ana, forgeTokenPath, "GET", nil); got == nil {
		t.Error("Ben's clear removed Ana's token")
	}
	if a := startEnvironment(ana, "dev-us-east1"); a.Status != http.StatusCreated {
		t.Errorf("Ana's dev environment after Ben's clear: %d %s", a.Status, a.Body)
	}

	if status, got, body := tokenState(t, ana, forgeTokenPath, "DELETE", nil); status != http.StatusOK || got != nil {
		t.Errorf("Ana's clear: %d %s, want no token", status, body)
	}
	if _, got, _ := tokenState(t, ana, forgeTokenPath, "GET", nil); got != nil {
		t.Error("Ana's token after her clear")
	}
	if strings.Contains(env.Logs(), secret) {
		t.Errorf("the Dispatcher's log holds the token:\n%s", env.Logs())
	}
}

func TestADevEnvironmentOfAPersonWithNoPersonalTokenIsRefused(t *testing.T) {
	for _, c := range []struct {
		name, missing string
		forge, claude bool
	}{
		{"no Personal Claude token", "your Personal Claude token, and you have none: set it", true, false},
		{"no Personal Bitbucket token", "your Personal Bitbucket token, and you have none: set it", false, true},
		{"no Personal token", "your Personal Bitbucket token and your Personal Claude token, and you have none: " +
			"set them", false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := environmentEnv(t)
			ana := env.Member("Ana")
			if c.forge {
				ana.SetForgeToken()
			}
			if c.claude {
				ana.SetClaudeToken("sk-ant-oat01-ana")
			}
			want := "a dev environment needs " + c.missing + " in Settings first (Console, Settings → Account: " +
				env.SolidTrace.URL() + "/example/settings/user)"

			a := startEnvironment(ana, "dev-us-east1")
			var problem dispatcherapi.Problem
			a.JSON(t, &problem)
			if a.Status != http.StatusConflict || problem.Error != want {
				t.Fatalf("the start: %d %s, want 409 with %q", a.Status, a.Body, want)
			}
			got := ana.CLI("env", "start", "--dispatcher", env.URL(), "--project", "shop", "--region", "us-east1")
			if got.Code != 1 || !strings.Contains(got.Stderr, "solidtrace env start: the Dispatcher answered 409: "+
				want+"\n") {
				t.Errorf("solidtrace env start: exit %d\n%s%s\nwant the whole message %q", got.Code, got.Stdout,
					got.Stderr, want)
			}
			var runs dispatcherapi.Runs
			ana.API("GET", "/api/v1/runs", nil).JSON(t, &runs)
			if len(runs.Runs) != 0 {
				t.Errorf("the refused starts made the Runs %+v, want none", runs.Runs)
			}

			if a := ana.API("POST", "/api/v1/runs", map[string]any{"project": "shop", "prompt": "Fix the cart"}); a.Status !=
				http.StatusCreated {
				t.Errorf("a task Run with no Personal token: %d %s, want 201", a.Status, a.Body)
			}
			ana.SetForgeToken()
			ana.SetClaudeToken("sk-ant-oat01-ana")
			if a := startEnvironment(ana, "dev-us-east1"); a.Status != http.StatusCreated {
				t.Errorf("the start after the sets: %d %s, want 201", a.Status, a.Body)
			}
		})
	}
}

func TestASetOfAForgeTokenThatIsNotValidIsRefused(t *testing.T) {
	env := environmentEnv(t)
	ana := env.Member("Ana")
	for _, c := range []struct {
		name string
		body any
		want string
	}{
		{"no token", map[string]string{"token": "  "}, "a Personal Bitbucket token is necessary"},
		{"a token with a space", map[string]string{"token": "ATATT secret"}, "printable ASCII with no space"},
		{"a token with a new line", map[string]string{"token": "ATATT\nsecret"}, "printable ASCII with no space"},
		{"a token over 8 KiB", map[string]string{"token": strings.Repeat("a", 8<<10+1)}, "at most 8 KiB"},
		{"an unknown field", map[string]string{"token": "ATATT-secret", "name": "Ana"}, "a JSON object with token"},
	} {
		a := ana.ConsoleAPI("PUT", forgeTokenPath, c.body)
		if a.Status != http.StatusBadRequest || !strings.Contains(string(a.Body), c.want) ||
			strings.Contains(string(a.Body), "secret") {
			t.Errorf("%s: %d %s, want 400 with %q and no token", c.name, a.Status, a.Body, c.want)
		}
	}
	if _, got, _ := tokenState(t, ana, forgeTokenPath, "GET", nil); got != nil {
		t.Error("a refused set kept a token")
	}
}

const claudeTokenPath = dispatcherapi.Path + dispatcherapi.PersonClaudeTokenPath

func TestAPersonSetsReadsAndClearsOnlyTheirOwnClaudeToken(t *testing.T) {
	env := environmentEnv(t)
	ana, ben := env.Member("Ana"), env.Member("Ben")
	const secret = "sk-ant-oat01-ana-secret"

	if status, setAt, body := tokenState(t, ana, claudeTokenPath, "GET", nil); status != http.StatusOK || setAt != nil {
		t.Fatalf("Ana's token before a set: %d %s, want no token", status, body)
	}
	status, setAt, body := tokenState(t, ana, claudeTokenPath, "PUT", map[string]string{"token": " " + secret + "\n"})
	if status != http.StatusOK || setAt == nil || !setAt.Equal(env.Clock.Now().UTC().Truncate(time.Microsecond)) ||
		strings.Contains(body, secret) {
		t.Fatalf("Ana's set: %d %s, want the time of the set and no token", status, body)
	}
	if _, got, body := tokenState(t, ana, claudeTokenPath, "GET", nil); got == nil || !got.Equal(*setAt) {
		t.Errorf("Ana's token after the set: %s", body)
	}
	if _, got, _ := tokenState(t, ana, forgeTokenPath, "GET", nil); got != nil {
		t.Error("the set of the Claude token set the Personal Bitbucket token")
	}
	if _, got, body := tokenState(t, ben, claudeTokenPath, "GET", nil); got != nil {
		t.Errorf("Ben's token: %s, want none: Ana's is not his", body)
	}
	if status, got, body := tokenState(t, ben, claudeTokenPath, "DELETE", nil); status != http.StatusOK || got != nil {
		t.Errorf("Ben's clear: %d %s", status, body)
	}
	if _, got, _ := tokenState(t, ana, claudeTokenPath, "GET", nil); got == nil {
		t.Error("Ben's clear removed Ana's token")
	}

	a := ana.ConsoleAPI("PUT", claudeTokenPath, map[string]string{"token": "Your token: sk-ant-oat01-secret"})
	if want := "paste only the token that claude setup-token prints"; a.Status != http.StatusBadRequest ||
		!strings.Contains(string(a.Body), want) || strings.Contains(string(a.Body), "secret") {
		t.Errorf("a set of more than the token: %d %s, want 400 with %q and no token", a.Status, a.Body, want)
	}
	if _, got, _ := tokenState(t, ana, claudeTokenPath, "GET", nil); got == nil || !got.Equal(*setAt) {
		t.Error("a refused set changed Ana's token")
	}

	if status, got, body := tokenState(t, ana, claudeTokenPath, "DELETE", nil); status != http.StatusOK || got != nil {
		t.Errorf("Ana's clear: %d %s, want no token", status, body)
	}
	if _, got, _ := tokenState(t, ana, claudeTokenPath, "GET", nil); got != nil {
		t.Error("Ana's token after her clear")
	}
	if strings.Contains(env.Logs(), secret) {
		t.Errorf("the Dispatcher's log holds the token:\n%s", env.Logs())
	}
}

func TestOnlyConsolesTokenSetsAndClearsAPersonalToken(t *testing.T) {
	env := environmentEnv(t)
	ana := env.Member("Ana")
	apiToken := "st_api_token_held_by_an_agent"
	env.SolidTrace.Token(apiToken, recorder.Answer{TokenType: "api_token", Sub: ana.Answer.Sub,
		Username: ana.Answer.Username, Name: ana.Answer.Name, Scope: "factory",
		Organizations: ana.Answer.Organizations})
	oauthToken := "st_oauth_token_of_another_client"
	env.SolidTrace.Token(oauthToken, recorder.Answer{TokenType: "access_token", Sub: ana.Answer.Sub,
		Username: ana.Answer.Username, Name: ana.Answer.Name, Scope: "factory",
		Organizations: ana.Answer.Organizations})

	for kind, path := range map[string]string{"Personal Bitbucket token": forgeTokenPath, "Personal Claude token": claudeTokenPath,
		"Dev environment sign-in token": dispatcherapi.Path + dispatcherapi.PersonSignInTokenPath} {
		for name, token := range map[string]string{"the CLI login token": ana.Token, "an API token": apiToken,
			"an OAuth token": oauthToken} {
			for _, method := range []string{"PUT", "DELETE"} {
				a := env.API(token, method, path, map[string]string{"token": "token-chosen-by-the-agent"})
				if a.Status != http.StatusForbidden || !strings.Contains(string(a.Body), "only Console sets and clears your "+kind) {
					t.Errorf("%s of the %s with %s: %d %s, want 403", method, kind, name, a.Status, a.Body)
				}
			}
			if a := env.API(token, "GET", path, nil); a.Status != http.StatusOK {
				t.Errorf("GET of the %s with %s: %d %s, want 200", kind, name, a.Status, a.Body)
			}
		}
		if _, got, _ := tokenState(t, ana, path, "GET", nil); got != nil {
			t.Fatalf("a token that is not Console's set the %s", kind)
		}

		if status, _, body := tokenState(t, ana, path, "PUT", map[string]string{"token": "token-of-ana"}); status != http.StatusOK {
			t.Fatalf("Console's set of the %s: %d %s", kind, status, body)
		}
		for name, token := range map[string]string{"the CLI login token": ana.Token, "an API token": apiToken} {
			if a := env.API(token, "DELETE", path, nil); a.Status != http.StatusForbidden {
				t.Errorf("DELETE of the %s with %s: %d %s, want 403", kind, name, a.Status, a.Body)
			}
		}
		if _, got, _ := tokenState(t, ana, path, "GET", nil); got == nil {
			t.Errorf("a token that is not Console's cleared the %s", kind)
		}
	}
}
