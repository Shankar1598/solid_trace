package wrapper_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"net/url"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
)

func cartImage(t *testing.T) []byte {
	t.Helper()
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	return picture.Bytes()
}

func TestTheAgentAddsChangesAndDeletesAnArtifactOnItsSocket(t *testing.T) {
	env, ana := newEnv(t)
	env.Forge.Push("example/shop", "main", map[string]string{factoryFile(""): linearServer}, "The Linear server")
	setRunSecret(t, env, "LINEAR_TOKEN", linearToken)
	picture := cartImage(t)
	notes := "# Cart\n\nThe key is " + linearToken + ".\n"
	env.Runner.Agent(takeTask, initLine(t), shell(`set -e
cd "$SOLIDTRACE_ARTIFACTS_DIR"
api=http://agent-socket/api/agent/v1
call() { curl -sS --fail-with-body --unix-socket "$SOLIDTRACE_AGENT_SOCKET" "$@"; }
id() { sed -n 's/.*"id":"\([^"]*\)".*/\1/p' "$1"; }
printf %s '`+base64.StdEncoding.EncodeToString(picture)+`' | base64 -d > cart.png
printf %s '`+base64.StdEncoding.EncodeToString([]byte(notes))+`' | base64 -d > notes.md
call --data-binary @cart.png "$api/agent-sessions/$CLAUDE_CODE_SESSION_ID/artifacts?caption=The%20cart" > added-image.json
call --data-binary @cart.png "$api/agent-sessions/$CLAUDE_CODE_SESSION_ID/artifacts?caption=Notes" > added-notes.json
call -X PATCH --data-binary @notes.md "$api/artifacts/$(id added-notes.json)?caption=`+
		url.QueryEscape("Notes on "+linearToken)+`" > changed.json
call -X DELETE "$api/artifacts/$(id added-image.json)" > deleted.json`),
		reply, reportStep("--outcome", "done", "--summary", "Fixed"), result, waitForEnd)

	id := start(t, env, ana, "Fix the cart")
	waitFor(t, env, ana, id, dispatcherapi.StateDone)

	token := firstToken(t, env)
	artifacts := env.SolidTrace.Artifacts()
	if len(artifacts) != 2 {
		t.Fatalf("SolidTrace has %d Artifacts, want 2", len(artifacts))
	}
	masked := strings.Repeat("*", len(linearToken))
	added, changed := artifacts[0], artifacts[1]
	if added.Session != token.AgentSessionIDs[0] || added.Caption != "The cart" || !added.Deleted ||
		!bytes.Equal(added.Bytes, picture) {
		t.Errorf("SolidTrace has %+v, want the deleted Artifact of the Agent session %s with the image's bytes", added,
			token.AgentSessionIDs[0])
	}
	if want := strings.ReplaceAll(notes, linearToken, masked); changed.Deleted || string(changed.Bytes) != want ||
		changed.Caption != "Notes on "+masked {
		t.Errorf("SolidTrace has the caption %q and %q, deleted %v; want the notes %q with the Run secret masked",
			changed.Caption, changed.Bytes, changed.Deleted, want)
	}
	for file, artifactID := range map[string]string{"added-image.json": added.ID, "added-notes.json": changed.ID,
		"changed.json": changed.ID, "deleted.json": added.ID} {
		answer := artifact(t, env, file)
		if !strings.Contains(answer, artifactID) || strings.Contains(answer, token.Secret) {
			t.Errorf("the agent got %s in %s, want the Artifact %s and not the Execution's token", answer, file, artifactID)
		}
	}
}

func TestTheAgentsCLIUploadsArtifactsAndPrintsTheRecordLink(t *testing.T) {
	env, ana := newEnv(t)
	picture := cartImage(t)
	const notes = "# Cart\n\nThe total is right.\n"
	const record = `{"version":2,"sessions":[],"pr":"https://bitbucket.org/example/shop/pull-requests/7","round":1,` +
		`"story":{"started_from":"s","changes":[],"reviews":[],"after_review":[],"sessions":[]},"reviews":[],` +
		`"findings":[],"confirmations":[]}`
	env.Runner.Agent(takeTask, initLine(t), shell(`set -e
cd "$SOLIDTRACE_ARTIFACTS_DIR"
link() { sed -n "$1s/ .*//p" added.txt; }
printf %s '`+base64.StdEncoding.EncodeToString(picture)+`' | base64 -d > cart.png
printf %s '`+base64.StdEncoding.EncodeToString([]byte(notes))+`' | base64 -d > notes.md
printf %s '`+record+`' > record.json
solidtrace artifact add cart.png notes.md --caption "The cart" > added.txt
solidtrace artifact update "$(link 1)" --caption "The new cart" > updated.txt
solidtrace artifact delete "$(link 2)" > deleted.txt
solidtrace review final record.json > final.txt`),
		reply, reportStep("--outcome", "done", "--summary", "Fixed"), result, waitForEnd)

	id := start(t, env, ana, "Fix the cart")
	waitFor(t, env, ana, id, dispatcherapi.StateDone)

	artifacts := env.SolidTrace.Artifacts()
	if len(artifacts) != 2 {
		t.Fatalf("SolidTrace has %d Artifacts, want 2\nwrapper output:\n%s", len(artifacts),
			env.Runner.Fake.Output(env.Runner.Dispatched()[0]))
	}
	session := firstToken(t, env).AgentSessionIDs[0]
	shown, text := artifacts[0], artifacts[1]
	if shown.Session != session || shown.Caption != "The new cart" || shown.Deleted || !bytes.Equal(shown.Bytes, picture) {
		t.Errorf("SolidTrace has %+v, want the image in the Agent session %s with the new caption", shown, session)
	}
	if text.Session != session || text.Caption != "The cart" || !text.Deleted || string(text.Bytes) != notes {
		t.Errorf("SolidTrace has %+v, want the deleted notes in the Agent session %s", text, session)
	}
	organization := env.Config.SolidTraceURL + "/" + factorytest.Organization.Slug
	imageLine := fmt.Sprintf("%s/artifacts/%s image/png %d B\n", organization, shown.ID, len(picture))
	textLink := organization + "/artifacts/" + text.ID
	for file, want := range map[string]string{
		"added.txt":   imageLine + fmt.Sprintf("%s text/markdown %d B\n", textLink, len(notes)),
		"updated.txt": imageLine,
		"deleted.txt": textLink + " deleted\n",
	} {
		if got := artifact(t, env, file); got != want {
			t.Errorf("the CLI printed %q in %s, want %q", got, file, want)
		}
	}
	link := "\nlink: " + organization + "/review_records/record?key=https%3A%2F%2Fbitbucket.org%2Fexample%2Fshop%2Fpull-requests%2F7\n"
	if got := artifact(t, env, "final.txt"); !strings.HasPrefix(got, "record: round 1, ") || !strings.HasSuffix(got, link) {
		t.Errorf("review final printed %q, want the record line and %q", got, link)
	}
}
