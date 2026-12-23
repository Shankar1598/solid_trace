package wrapper_test

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"net/url"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

func TestTheAgentAddsChangesAndDeletesAnArtifactOnItsSocket(t *testing.T) {
	env, ana := newEnv(t)
	env.Forge.Push("example/shop", "main", map[string]string{factoryFile(""): linearServer}, "The Linear server")
	setRunSecret(t, env, "LINEAR_TOKEN", linearToken)
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	notes := "# Cart\n\nThe key is " + linearToken + ".\n"
	env.Runner.Agent(takeTask, initLine(t), shell(`set -e
cd "$SOLIDTRACE_ARTIFACTS_DIR"
api=http://agent-socket/api/agent/v1
call() { curl -sS --fail-with-body --unix-socket "$SOLIDTRACE_AGENT_SOCKET" "$@"; }
id() { sed -n 's/.*"id":"\([^"]*\)".*/\1/p' "$1"; }
printf %s '`+base64.StdEncoding.EncodeToString(picture.Bytes())+`' | base64 -d > cart.png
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
		!bytes.Equal(added.Bytes, picture.Bytes()) {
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
