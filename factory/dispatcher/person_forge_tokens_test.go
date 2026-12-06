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

// The person's own forge token, for dev environments.

const forgeTokenPath = dispatcherapi.Path + dispatcherapi.PersonForgeTokenPath

// forgeTokenState sends the method to the person's token, as Console
// does, and gives the answer's state.
func forgeTokenState(t *testing.T, p *factorytest.Person, method string, body any) (int, *time.Time, string) {
	t.Helper()
	a := p.ConsoleAPI(method, forgeTokenPath, body)
	var state dispatcherapi.PersonForgeToken
	if a.Status == http.StatusOK {
		a.JSON(t, &state)
	}
	return a.Status, state.SetAt, string(a.Body)
}

// A person sets, reads and clears only their own token. No answer and
// no log line holds the token: an answer has only when it was set.
func TestAPersonSetsReadsAndClearsOnlyTheirOwnForgeToken(t *testing.T) {
	env := environmentEnv(t)
	ana, ben := env.Member("Ana"), env.Member("Ben")
	const secret = "ATATT3xFfGF0-ana-secret"

	if status, setAt, body := forgeTokenState(t, ana, "GET", nil); status != http.StatusOK || setAt != nil {
		t.Fatalf("Ana's token before a set: %d %s, want no token", status, body)
	}
	status, setAt, body := forgeTokenState(t, ana, "PUT", map[string]string{"token": " " + secret + "\n"})
	if status != http.StatusOK || setAt == nil || !setAt.Equal(env.Clock.Now().UTC().Truncate(time.Microsecond)) ||
		strings.Contains(body, secret) {
		t.Fatalf("Ana's set: %d %s, want the time of the set and no token", status, body)
	}
	if _, got, body := forgeTokenState(t, ana, "GET", nil); got == nil || !got.Equal(*setAt) || strings.Contains(body, secret) {
		t.Errorf("Ana's token after the set: %s", body)
	}

	// Ben sees and clears only his own: Ana's token stays.
	if _, got, body := forgeTokenState(t, ben, "GET", nil); got != nil {
		t.Errorf("Ben's token: %s, want none: Ana's is not his", body)
	}
	if status, got, body := forgeTokenState(t, ben, "DELETE", nil); status != http.StatusOK || got != nil {
		t.Errorf("Ben's clear: %d %s", status, body)
	}
	if _, got, _ := forgeTokenState(t, ana, "GET", nil); got == nil {
		t.Error("Ben's clear removed Ana's token")
	}
	if a := startEnvironment(ana, "dev-us-east1"); a.Status != http.StatusCreated {
		t.Errorf("Ana's dev environment after Ben's clear: %d %s", a.Status, a.Body)
	}

	// Ana clears hers.
	if status, got, body := forgeTokenState(t, ana, "DELETE", nil); status != http.StatusOK || got != nil {
		t.Errorf("Ana's clear: %d %s, want no token", status, body)
	}
	if _, got, _ := forgeTokenState(t, ana, "GET", nil); got != nil {
		t.Error("Ana's token after her clear")
	}
	if strings.Contains(env.Logs(), secret) {
		t.Errorf("the Dispatcher's log holds the token:\n%s", env.Logs())
	}
}

// A dev environment of a person with no token is refused at the start,
// with what to do. A task Run needs no token of the person.
func TestADevEnvironmentOfAPersonWithNoForgeTokenIsRefused(t *testing.T) {
	env := environmentEnv(t)
	ana := env.Member("Ana")
	const want = "set your Personal Bitbucket token in Settings first"

	a := startEnvironment(ana, "dev-us-east1")
	if a.Status != http.StatusConflict || !strings.Contains(string(a.Body), want) {
		// The CLI waits for a dev environment that it started: stop here.
		t.Fatalf("the start with no token: %d %s, want 409 with %q", a.Status, a.Body, want)
	}
	got := ana.CLI("env", "start", "--dispatcher", env.URL(), "--project", "shop", "--region", "us-east1")
	if got.Code == 0 || !strings.Contains(got.Stderr+got.Stdout, want) {
		t.Errorf("solidtrace env start with no token: exit %d\n%s%s", got.Code, got.Stdout, got.Stderr)
	}
	if a := ana.API("POST", "/api/v1/runs", map[string]any{"project": "shop", "prompt": "Fix the cart"}); a.Status !=
		http.StatusCreated {
		t.Errorf("a task Run with no token: %d %s, want 201", a.Status, a.Body)
	}
	ana.SetForgeToken()
	if a := startEnvironment(ana, "dev-us-east1"); a.Status != http.StatusCreated {
		t.Errorf("the start after the set: %d %s, want 201", a.Status, a.Body)
	}
	var runs dispatcherapi.Runs
	ana.API("GET", "/api/v1/environments", nil).JSON(t, &runs)
	if len(runs.Runs) != 1 {
		t.Errorf("Ana has %d dev environments, want 1: the refused starts made none", len(runs.Runs))
	}
}

// A set that is not valid is refused with the reason, and the reason
// never holds the token.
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
	if _, got, _ := forgeTokenState(t, ana, "GET", nil); got != nil {
		t.Error("a refused set kept a token")
	}
}

// Only Console's own token sets and clears the Personal Bitbucket token:
// a token must not set another token. A CLI login token, an API token
// with the factory Scope and an OAuth token of another client get 403,
// and the token stays as it was. Each can read when it was set.
func TestOnlyConsolesTokenSetsAndClearsThePersonalBitbucketToken(t *testing.T) {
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

	for name, token := range map[string]string{"the CLI login token": ana.Token, "an API token": apiToken,
		"an OAuth token": oauthToken} {
		for _, method := range []string{"PUT", "DELETE"} {
			a := env.API(token, method, forgeTokenPath, map[string]string{"token": "ATATT-chosen-by-the-agent"})
			if a.Status != http.StatusForbidden || !strings.Contains(string(a.Body), "only Console sets and clears") {
				t.Errorf("%s with %s: %d %s, want 403", method, name, a.Status, a.Body)
			}
		}
		if a := env.API(token, "GET", forgeTokenPath, nil); a.Status != http.StatusOK {
			t.Errorf("GET with %s: %d %s, want 200", name, a.Status, a.Body)
		}
	}
	if _, got, _ := forgeTokenState(t, ana, "GET", nil); got != nil {
		t.Fatal("a token that is not Console's set the Personal Bitbucket token")
	}

	ana.SetForgeToken()
	for name, token := range map[string]string{"the CLI login token": ana.Token, "an API token": apiToken} {
		if a := env.API(token, "DELETE", forgeTokenPath, nil); a.Status != http.StatusForbidden {
			t.Errorf("DELETE with %s: %d %s, want 403", name, a.Status, a.Body)
		}
	}
	if _, got, _ := forgeTokenState(t, ana, "GET", nil); got == nil {
		t.Error("a token that is not Console's cleared the Personal Bitbucket token")
	}
}
