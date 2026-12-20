package command_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/solidtrace/cli/command"
)

const secretValue = "ghp_not-a-real-token"

// console is a Console that answers POST /api/settings/:operation. The
// answers are the tools' texts, as Console gives them.
type console struct {
	mu       sync.Mutex
	calls    []consoleCall
	answers  map[string]string
	failed   map[string]bool
	status   int
	problem  string
	server   *httptest.Server
	tokenSet string
}

type consoleCall struct {
	Operation string
	Auth      string
	Agent     string
	Body      map[string]any
	Raw       string
}

func (c *console) handle(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	call := consoleCall{Operation: strings.TrimPrefix(r.URL.Path, "/api/settings/"), Auth: r.Header.Get("Authorization"),
		Agent: r.UserAgent(), Raw: string(data)}
	_ = json.Unmarshal(data, &call.Body)
	c.mu.Lock()
	c.calls = append(c.calls, call)
	c.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if c.status != 0 {
		w.WriteHeader(c.status)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": c.problem, "error_description": "no"})
		return
	}
	key, _ := call.Body["key"].(string)
	answer := c.answers[call.Operation+" "+key]
	if answer == "" {
		answer = c.answers[call.Operation]
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"error": c.failed[call.Operation+" "+key] || c.failed[call.Operation], "text": answer})
}

func (c *console) last() consoleCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls[len(c.calls)-1]
}

func (c *console) count(operation string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, call := range c.calls {
		if call.Operation == operation {
			n++
		}
	}
	return n
}

func settingsWorld(t *testing.T) (*world, *console) {
	t.Helper()
	w := newWorld(t, acme)
	w.signIn()
	c := &console{answers: map[string]string{}, failed: map[string]bool{}}
	c.server = httptest.NewServer(http.HandlerFunc(c.handle))
	t.Cleanup(c.server.Close)
	file := w.storedFile()
	file["sign_ins"].(map[string]any)[file["default"].(string)].(map[string]any)["instance_url"] = c.server.URL
	data, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.credentialsFile(), data, 0o600); err != nil {
		t.Fatal(err)
	}
	w.stdout, w.stderr = &syncBuffer{}, &syncBuffer{}
	return w, c
}

func (w *world) runWith(env command.Env, args ...string) int {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return command.Run(ctx, args, env)
}

const listAnswer = `{"organization":"acme","settings":[
{"key":"organization.name","scope":"organization","type":"string","description":"The name.","role":"organization_admin","can_change":true,"needs_confirm":false,"value":"Acme"},
{"key":"agent_sessions.captured_repositories","scope":"agent_sessions","type":"string_list","description":"Repos.","role":"organization_admin","can_change":true,"needs_confirm":true,"value":["github.com/acme/shop","github.com/acme/*"]},
{"key":"agent_sessions.github_token","scope":"agent_sessions","type":"secret","description":"A token.","role":"organization_admin","can_change":true,"needs_confirm":false,"secret_state":"set"},
{"key":"agent_sessions.artifact_retention_days","scope":"agent_sessions","type":"integer","min":1,"max":3650,"description":"Days.","role":"organization_admin","can_change":false,"needs_confirm":false,"value":30}
]}
Console: https://console.example.com/acme/settings/agent_sessions`

func rowAnswer(row string) string {
	return `{"organization":"acme","settings":[` + row + `]}` + "\nConsole: https://console.example.com/acme/settings/organization"
}

const (
	nameRow    = `{"key":"organization.name","scope":"organization","type":"string","description":"The name of the Organization.","role":"organization_admin","can_change":true,"needs_confirm":false,"value":"Acme"}`
	listRow    = `{"key":"agent_sessions.captured_repositories","scope":"agent_sessions","type":"string_list","description":"Repos.","role":"organization_admin","can_change":true,"needs_confirm":true,"value":[]}`
	secretRow  = `{"key":"agent_sessions.github_token","scope":"agent_sessions","type":"secret","description":"A token.","role":"organization_admin","can_change":true,"needs_confirm":false,"secret_state":"unset"}`
	savedName  = `{"organization":"acme","key":"organization.name","saved":true,"setting":` + `{"key":"organization.name","type":"string","value":"Acme Inc","can_change":true},"notes":[]}`
	savedToken = `{"organization":"acme","key":"agent_sessions.github_token","saved":true,"setting":{"key":"agent_sessions.github_token","type":"secret","secret_state":"set"},"notes":[]}`
)

func TestSettingsListPrintsATableWithTheSignInTokenAndNeverASecretValue(t *testing.T) {
	w, c := settingsWorld(t)
	c.answers["list"] = listAnswer

	if code := w.run("settings", "list", "--scope", "agent_sessions"); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, w.stderr)
	}

	call := c.last()
	if call.Body["scope"] != "agent_sessions" {
		t.Errorf("scope sent: %v", call.Body)
	}
	if want := "Bearer " + w.stored()["access_token"].(string); call.Auth != want {
		t.Errorf("Authorization %q is not the stored access token", call.Auth)
	}
	if !strings.HasPrefix(call.Agent, "solidtrace/v0.19.0") {
		t.Errorf("User-Agent %q", call.Agent)
	}
	out := w.stdout.String()
	for _, want := range []string{
		"organization: acme\n",
		"settings[4]{key,type,value,can_change}:\n",
		`  organization.name,string,Acme,yes`,
		`  agent_sessions.captured_repositories,string_list,"github.com/acme/shop, github.com/acme/*",yes`,
		`  agent_sessions.github_token,secret,<set>,yes`,
		`  agent_sessions.artifact_retention_days,integer,"30",no`,
		"help[3]:\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
}

func TestSettingsGetShowsTheDescriptionRangeAndRole(t *testing.T) {
	w, c := settingsWorld(t)
	c.answers["list"] = rowAnswer(`{"key":"agent_sessions.artifact_retention_days","scope":"agent_sessions","type":"integer","min":1,"max":3650,"description":"How many days an Artifact is kept.","role":"organization_admin","can_change":true,"needs_confirm":false,"value":30}`)

	if code := w.run("settings", "get", "agent_sessions.artifact_retention_days"); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, w.stderr)
	}

	if c.last().Body["key"] != "agent_sessions.artifact_retention_days" {
		t.Errorf("sent %v", c.last().Body)
	}
	for _, want := range []string{"key: agent_sessions.artifact_retention_days\n", "type: integer\n", "value: \"30\"\n", "can_change: yes\n",
		"min: \"1\"\n", "max: \"3650\"\n", "description: How many days an Artifact is kept.\n", "page: \"https://console.example.com/acme/settings/organization\"\n"} {
		if !strings.Contains(w.stdout.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, w.stdout)
		}
	}
}

func TestSettingsSetSendsTheValueAsTextAndAConfirmOnlyWhenAsked(t *testing.T) {
	w, c := settingsWorld(t)
	c.answers["list"] = rowAnswer(nameRow)
	c.answers["update"] = savedName

	if code := w.run("settings", "set", "organization.name", "Acme Inc"); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, w.stderr)
	}

	body := c.last().Body
	if body["key"] != "organization.name" || body["value"] != "Acme Inc" || body["confirmed"] != false {
		t.Errorf("update sent %v", body)
	}
	if !strings.Contains(w.stdout.String(), "saved: organization.name\nvalue: Acme Inc\n") {
		t.Errorf("stdout:\n%s", w.stdout)
	}

	w.stdout = &syncBuffer{}
	if code := w.run("settings", "set", "organization.name", "Acme Inc", "--confirm"); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, w.stderr)
	}
	if c.last().Body["confirmed"] != true {
		t.Errorf("--confirm sent %v", c.last().Body)
	}
}

func TestSettingsSetOfAListSendsEachValueAsAnEntryAndAnEmptyValueEmptiesIt(t *testing.T) {
	w, c := settingsWorld(t)
	c.answers["list"] = rowAnswer(listRow)
	c.answers["update"] = `{"setting":{"key":"agent_sessions.captured_repositories","type":"string_list","value":["a/b/c","a/b/*"]},"notes":["Agent sessions are on now."]}`

	if code := w.run("settings", "set", "agent_sessions.captured_repositories", "a/b/c", "a/b/*", "--confirm"); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, w.stderr)
	}
	if got := c.last().Body["value"]; !equalStrings(got, []string{"a/b/c", "a/b/*"}) {
		t.Errorf("value sent: %v", got)
	}
	for _, want := range []string{`value: "a/b/c, a/b/*"`, "notes[1]:\n  Agent sessions are on now.\n"} {
		if !strings.Contains(w.stdout.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, w.stdout)
		}
	}

	if code := w.run("settings", "set", "agent_sessions.captured_repositories", ""); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, w.stderr)
	}
	if got := c.last().Body["value"]; !equalStrings(got, nil) {
		t.Errorf("an empty VALUE sent %#v, want []", got)
	}
}

func equalStrings(got any, want []string) bool {
	list, ok := got.([]any)
	if !ok || len(list) != len(want) {
		return false
	}
	for i := range want {
		if list[i] != want[i] {
			return false
		}
	}
	return true
}

func TestSettingsSetUnsetSendsNullAndRefusesAValueWithIt(t *testing.T) {
	w, c := settingsWorld(t)
	c.answers["list"] = rowAnswer(secretRow)
	c.answers["update"] = strings.Replace(savedToken, `"secret_state":"set"`, `"secret_state":"unset"`, 1)

	if code := w.run("settings", "set", "agent_sessions.github_token", "--unset"); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, w.stderr)
	}
	if v, present := c.last().Body["value"]; !present || v != nil {
		t.Errorf("--unset sent %v", c.last().Body)
	}
	if !strings.Contains(w.stdout.String(), "secret: unset\n") {
		t.Errorf("stdout:\n%s", w.stdout)
	}

	before := c.count("update")
	if code := w.run("settings", "set", "agent_sessions.github_token", "x", "--unset"); code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
	if c.count("update") != before {
		t.Errorf("a call that fails to parse reached Console")
	}
}

func TestSettingsSetRefusesASecretInTheArgumentsAndNeverSendsItOrPrintsIt(t *testing.T) {
	w, c := settingsWorld(t)
	c.answers["list"] = rowAnswer(secretRow)

	code := w.run("settings", "set", "agent_sessions.github_token", secretValue)

	if code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
	if c.count("update") != 0 {
		t.Errorf("the secret reached Console")
	}
	for _, out := range []string{w.stdout.String(), w.stderr.String()} {
		if strings.Contains(out, secretValue) {
			t.Errorf("the output has the secret:\n%s", out)
		}
	}
	if !strings.Contains(w.stderr.String(), "is a secret, so give no VALUE") {
		t.Errorf("stderr:\n%s", w.stderr)
	}
}

func TestSettingsSetReadsASecretFromTheHiddenPromptOrFromStdin(t *testing.T) {
	w, c := settingsWorld(t)
	c.answers["list"] = rowAnswer(secretRow)
	c.answers["update"] = savedToken

	term := &fakeTerminal{lines: []string{secretValue}}
	env := w.env()
	env.OpenTerminal = func() (command.Terminal, error) { return term, nil }
	if code := w.runWith(env, "settings", "set", "agent_sessions.github_token"); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, w.stderr)
	}
	if c.last().Body["value"] != secretValue {
		t.Errorf("the prompt's secret was not sent: %v", c.last().Body)
	}
	if len(term.hidden) != 1 || !term.hidden[0] {
		t.Errorf("the prompt was not hidden: %v", term.hidden)
	}
	if strings.Contains(w.stdout.String()+w.stderr.String(), secretValue) {
		t.Errorf("the output has the secret")
	}

	env = w.env()
	env.Stdin = strings.NewReader(secretValue + "\n")
	env.OpenTerminal = func() (command.Terminal, error) { t.Error("the terminal opened with --stdin"); return nil, nil }
	if code := w.runWith(env, "settings", "set", "agent_sessions.github_token", "--stdin"); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, w.stderr)
	}
	if c.last().Body["value"] != secretValue {
		t.Errorf("the stdin secret was not sent without its newline: %q", c.last().Body["value"])
	}
	if strings.Contains(c.last().Raw, "\\n") {
		t.Errorf("the body has a newline: %s", c.last().Raw)
	}
}

func TestSettingsSetOfASecretWithNoTerminalReadsStdinAndRefusesAnEmptyOne(t *testing.T) {
	w, c := settingsWorld(t)
	c.answers["list"] = rowAnswer(secretRow)
	c.answers["update"] = savedToken
	env := w.env()
	env.Stdin = strings.NewReader("")

	if code := w.runWith(env, "settings", "set", "agent_sessions.github_token"); code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if c.count("update") != 0 || !strings.Contains(w.stderr.String(), "the secret is empty") {
		t.Errorf("updates: %d, stderr:\n%s", c.count("update"), w.stderr)
	}
}

func TestSettingsSetPrintsConsolesRefusalAndTellsHowToConfirm(t *testing.T) {
	w, c := settingsWorld(t)
	c.answers["list"] = rowAnswer(listRow)
	c.answers["update"] = `Not saved: the capture notice is not confirmed. Show the person this notice: "I told the engineers". Call again with confirmed: true only when they say that they did.`
	c.failed["update"] = true

	code := w.run("settings", "set", "agent_sessions.captured_repositories", "github.com/acme/shop")

	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	for _, want := range []string{`I told the engineers`, "Call again with --confirm only when", "Run the command again with --confirm only when they say yes"} {
		if !strings.Contains(w.stderr.String(), want) {
			t.Errorf("stderr lacks %q:\n%s", want, w.stderr)
		}
	}
	if strings.Contains(w.stderr.String(), "confirmed: true") {
		t.Errorf("stderr says the tool's argument, not the flag:\n%s", w.stderr)
	}
}

func TestSettingsSetOfAnUnknownKeyPrintsConsolesError(t *testing.T) {
	w, c := settingsWorld(t)
	c.answers["list"] = "No setting nope. list_settings lists them."
	c.failed["list"] = true

	if code := w.run("settings", "set", "nope", "x"); code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if c.count("update") != 0 || !strings.Contains(w.stderr.String(), "No setting nope.") {
		t.Errorf("updates: %d, stderr:\n%s", c.count("update"), w.stderr)
	}
}

func TestSettingsHistoryPrintsTheConfirms(t *testing.T) {
	w, c := settingsWorld(t)
	c.answers["history"] = `{"organization":"acme","confirmations":[` +
		`{"user":"Ada","at":"2026-11-14T10:00:00Z","entries":["github.com/acme/shop","github.com/acme/api"]},` +
		`{"user":null,"at":"2026-11-13T10:00:00Z","entries":["github.com/acme/*"]}]}`

	if code := w.run("settings", "history"); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, w.stderr)
	}

	for _, want := range []string{"confirmations[2]{when,who,repositories}:\n",
		`  "2026-11-14T10:00:00Z",Ada,"github.com/acme/shop, github.com/acme/api"`,
		`  "2026-11-13T10:00:00Z",A removed user,github.com/acme/*`} {
		if !strings.Contains(w.stdout.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, w.stdout)
		}
	}
}

func TestSettingsTestEmailSendsToYouOrToTheAddress(t *testing.T) {
	w, c := settingsWorld(t)
	c.answers["test_email"] = `{"sent":true,"to":"ada@example.com"}`

	if code := w.run("settings", "test-email", "--to", "ada@example.com"); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, w.stderr)
	}
	if c.last().Body["to"] != "ada@example.com" || w.stdout.String() != "sent: yes\nto: ada@example.com\n" {
		t.Errorf("sent %v, stdout:\n%s", c.last().Body, w.stdout)
	}

	c.answers["test_email"] = "The test email wasn't sent: 535 5.7.8 Authentication credentials invalid"
	c.failed["test_email"] = true
	if code := w.run("settings", "test-email"); code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if _, has := c.last().Body["to"]; has {
		t.Errorf("a call with no --to sent %v", c.last().Body)
	}
	if !strings.Contains(w.stderr.String(), "535 5.7.8") {
		t.Errorf("stderr:\n%s", w.stderr)
	}
}

func TestAdminSnippetsPrintsOnlyTheJSONOnStdout(t *testing.T) {
	w, c := settingsWorld(t)
	c.answers["snippets"] = `{"kind":"telemetry","snippet":"{\n  \"env\": {\n    \"CLAUDE_CODE_ENABLE_TELEMETRY\": \"1\"\n  }\n}","notes":["The Agent Project has no key yet, so the block shows <key>."]}`

	if code := w.run("admin", "snippets", "telemetry"); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, w.stderr)
	}

	if c.last().Body["kind"] != "telemetry" || c.last().Body["with_telemetry"] != false {
		t.Errorf("sent %v", c.last().Body)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(w.stdout.String()), &parsed); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, w.stdout)
	}
	if !strings.Contains(w.stderr.String(), "no key yet") {
		t.Errorf("the notes are not on stderr:\n%s", w.stderr)
	}

	if code := w.run("admin", "snippets", "managed-settings", "--with-telemetry"); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, w.stderr)
	}
	if c.last().Body["kind"] != "managed_settings" || c.last().Body["with_telemetry"] != true {
		t.Errorf("sent %v", c.last().Body)
	}
	if code := w.run("admin", "snippets", "telemetry", "--with-telemetry"); code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
	if code := w.run("admin", "snippets", "other"); code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
}

func TestSettingsTellsAnOldSignInToLogInAgainAndNeedsASignIn(t *testing.T) {
	w, c := settingsWorld(t)
	c.status, c.problem = http.StatusForbidden, "insufficient_scope"

	if code := w.run("settings", "list"); code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if !strings.Contains(w.stderr.String(), "run 'solidtrace login' again") {
		t.Errorf("stderr:\n%s", w.stderr)
	}

	signedOut := newWorld(t, acme)
	if code := signedOut.run("settings", "list"); code != 1 || !strings.Contains(signedOut.stderr.String(), "not signed in") {
		t.Errorf("exit %d, stderr:\n%s", code, signedOut.stderr)
	}
}

func TestTheTopLevelHelpListsSettingsAndAdmin(t *testing.T) {
	w := newWorld(t, acme)

	if code := w.run("--help"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	for _, want := range []string{"  settings list|get|set|history|test-email  ", "  admin snippets  "} {
		if !strings.Contains(w.stdout.String(), want) {
			t.Errorf("the index lacks %q:\n%s", want, w.stdout)
		}
	}
	w.stdout = &syncBuffer{}
	if code := w.run("settings", "--help"); code != 0 || !strings.Contains(w.stdout.String(), "solidtrace settings set KEY") {
		t.Errorf("exit %d:\n%s", code, w.stdout)
	}
}

func TestTheHelpOfAdminSnippetsNamesNoPage(t *testing.T) {
	w := newWorld(t, acme)

	if code := w.run("--help"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	index := w.stdout.String()
	w.stdout = &syncBuffer{}
	if code := w.run("admin", "--help"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	for _, out := range []string{index, w.stdout.String()} {
		if strings.Contains(out, "Capture setup") {
			t.Errorf("the help names the Capture setup page, which is gone:\n%s", out)
		}
	}
	if !strings.Contains(w.stdout.String(), "solidtrace admin snippets telemetry") {
		t.Errorf("admin --help:\n%s", w.stdout)
	}
}
