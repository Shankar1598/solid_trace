package main_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func callArtifact(t *testing.T, app *fiber.App, method, path, secret string, body []byte) agentAnswer {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := app.Test(req, 30000)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	answer := agentAnswer{status: resp.StatusCode, raw: string(raw)}
	_ = json.Unmarshal(raw, &answer.body)
	return answer
}

func agentArtifactPath(id, caption string) string {
	path := "/api/agent/v1/artifacts/" + id
	if caption != "-" {
		path += "?caption=" + url.QueryEscape(caption)
	}
	return path
}

func artifactRowOf(t *testing.T, env *TestEnv, id string) map[string]any {
	t.Helper()
	_, body := readArtifact(t, env, "/artifacts/"+id, nil)
	var row map[string]any
	if err := json.Unmarshal(body, &row); err != nil {
		t.Fatalf("Read the row of %s: %v: %s", id, err, body)
	}
	return row
}

func TestArtifactChangesOverTheAgentAPI(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()
	o := newAgentOrganization(t, env)
	write := []string{"sessions:write"}
	admin := o.rows.user()
	o.rows.insert("INSERT INTO organizations_users (organization_id, user_id, role, created_at, updated_at) VALUES (?, ?, 1, ?, ?)",
		o.organization, admin, railsTime(o.rows.now), railsTime(o.rows.now))
	adminSecret, _ := o.rows.apiToken(apiTokenRow{user: admin, organization: o.organization, scopes: write})
	runToken := func(user int64, session string) string {
		_, dispatcher := o.rows.apiToken(apiTokenRow{user: user, organization: o.organization, scopes: []string{"tokens:create"}})
		secret, _ := o.rows.apiToken(apiTokenRow{user: user, organization: o.organization, scopes: write,
			sessionIDs: []string{session}, parent: dispatcher})
		return secret
	}
	runOfTheSession := runToken(o.otherUser, laptopSession)
	runOfAnotherSession := runToken(o.user, runSession)
	ownTokenLimitedToTheSession, _ := o.rows.apiToken(apiTokenRow{user: o.otherUser, organization: o.organization, scopes: write,
		sessionIDs: []string{laptopSession}})
	upload := func(caption string, data []byte) string {
		t.Helper()
		answer := uploadArtifact(t, env, o.secret, laptopSession, caption, data, nil)
		expectStatus(t, answer, 201)
		return answer.body["id"].(string)
	}

	t.Run("the uploader changes the caption and the file, and the id and link stay", func(t *testing.T) {
		id := upload("The cart page", artifactOf(pngBytes, 500))
		report := "# Flow report\n\nAll passed.\n"
		answer := callArtifact(t, env.App, "PATCH", agentArtifactPath(id, "Flow report"), o.secret, []byte(report))
		expectStatus(t, answer, 200)
		if answer.body["id"] != id || !strings.HasSuffix(answer.body["url"].(string), "/artifacts/"+id) || answer.body["content_type"] != "text/markdown" {
			t.Errorf("Expected the same id and link with text/markdown, got %s", answer.raw)
		}
		row := artifactRowOf(t, env, id)
		if row["caption"] != "Flow report" || row["changed_at"] == nil {
			t.Errorf("Expected the new caption and changed_at, got %v", row)
		}
		if resp, body := readArtifact(t, env, "/artifacts/"+id+"/content", nil); resp.StatusCode != 200 || string(body) != report {
			t.Errorf("Expected the new file, got %d: %q", resp.StatusCode, body)
		}
		expectStatus(t, callArtifact(t, env.App, "PATCH", agentArtifactPath(id, ""), o.secret, nil), 200)
		if row := artifactRowOf(t, env, id); row["caption"] != nil {
			t.Errorf("Expected an empty caption to remove it, got %v", row["caption"])
		}
	})

	t.Run("an Admin and a token of the Run of the Artifact's Agent session change it", func(t *testing.T) {
		id := upload("", artifactOf(pngBytes, 510))
		expectStatus(t, callArtifact(t, env.App, "PATCH", agentArtifactPath(id, "By the Admin"), adminSecret, nil), 200)
		if row := artifactRowOf(t, env, id); row["changed_by_user_id"] != float64(admin) || row["uploaded_by_user_id"] != float64(o.user) {
			t.Errorf("Expected changed by the Admin %d and uploaded by %d, got %v", admin, o.user, row)
		}
		expectStatus(t, callArtifact(t, env.App, "PATCH", agentArtifactPath(id, "By the Run"), runOfTheSession, nil), 200)
		if row := artifactRowOf(t, env, id); row["caption"] != "By the Run" || row["changed_by_user_id"] != float64(o.otherUser) {
			t.Errorf("Expected the Run's caption, changed by the Run's person %d, got %v", o.otherUser, row)
		}
	})

	t.Run("another member, also with an own token limited to the Artifact's Agent session, and a token of another Run of the uploader, are refused with 403", func(t *testing.T) {
		id := upload("Kept", artifactOf(pngBytes, 520))
		for name, secret := range map[string]string{"another member": o.otherSecret, "another Run": runOfAnotherSession,
			"another member's own token limited to the session": ownTokenLimitedToTheSession} {
			for _, method := range []string{"PATCH", "DELETE"} {
				answer := callArtifact(t, env.App, method, agentArtifactPath(id, "Changed"), secret, nil)
				if answer.status != 403 || !strings.Contains(answer.raw, "Only the person who uploaded") {
					t.Errorf("%s %s: expected 403, got %d: %s", name, method, answer.status, answer.raw)
				}
			}
		}
		if row := artifactRowOf(t, env, id); row["caption"] != "Kept" || row["deleted_at"] != nil {
			t.Errorf("Expected the row as it was, got %v", row)
		}
	})

	t.Run("a token of another Organization, an unknown id and an id that is not a UUID get 404", func(t *testing.T) {
		id := upload("", artifactOf(pngBytes, 530))
		globex := o.rows.organization("Globex")
		o.rows.member(globex, o.user)
		globexSecret, _ := o.rows.apiToken(apiTokenRow{user: o.user, organization: globex, scopes: write})
		for _, c := range []struct{ secret, id string }{
			{globexSecret, id}, {o.secret, "5f0c1d2e-3a4b-4c5d-8e6f-7a8b9c0d1e2f"}, {o.secret, "not-an-id"},
		} {
			for _, method := range []string{"PATCH", "DELETE"} {
				expectStatus(t, callArtifact(t, env.App, method, agentArtifactPath(c.id, "Changed"), c.secret, nil), 404)
			}
		}
	})

	t.Run("a file that another Artifact of the Agent session has is 409, and a change with nothing is 400", func(t *testing.T) {
		first := artifactOf(pngBytes, 540)
		upload("", first)
		id := upload("", artifactOf(pngBytes, 541))
		answer := callArtifact(t, env.App, "PATCH", agentArtifactPath(id, "-"), o.secret, first)
		if answer.status != 409 || !strings.Contains(answer.raw, "same file") {
			t.Errorf("Expected 409 for the same file, got %d: %s", answer.status, answer.raw)
		}
		expectStatus(t, callArtifact(t, env.App, "PATCH", agentArtifactPath(id, "-"), o.secret, nil), 400)
		expectStatus(t, callArtifact(t, env.App, "PATCH", agentArtifactPath(id, "-"), o.secret, []byte("%PDF-1.7\n\xe2\xe3")), 415)
	})

	t.Run("the uploader deletes it: the row names the person, the bytes are gone, a change is 410 and a delete again is the same", func(t *testing.T) {
		id := upload("", artifactOf(pngBytes, 550))
		stored := storedArtifacts(t, env)
		answer := callArtifact(t, env.App, "DELETE", agentArtifactPath(id, "-"), o.secret, nil)
		expectStatus(t, answer, 200)
		if answer.body["deleted_at"] == nil || !strings.HasSuffix(answer.body["url"].(string), "/artifacts/"+id) {
			t.Errorf("Expected deleted_at and the link, got %s", answer.raw)
		}
		if row := artifactRowOf(t, env, id); row["deleted_by_user_id"] != float64(o.user) {
			t.Errorf("Expected deleted by %d, got %v", o.user, row["deleted_by_user_id"])
		}
		if n := storedArtifacts(t, env); n != stored-1 {
			t.Errorf("Expected 1 stored file less, got %d after %d", n, stored)
		}
		expectStatus(t, callArtifact(t, env.App, "PATCH", agentArtifactPath(id, "Again"), o.secret, nil), 410)
		again := callArtifact(t, env.App, "DELETE", agentArtifactPath(id, "-"), adminSecret, nil)
		expectStatus(t, again, 200)
		if again.body["deleted_at"] != answer.body["deleted_at"] {
			t.Errorf("Expected the first delete again, got %s", again.raw)
		}
	})
}

func TestArtifactChangesOverTheInternalAPI(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()
	o := newAgentOrganization(t, env)
	answer := uploadArtifact(t, env, o.secret, laptopSession, "Before", artifactOf(pngBytes, 500), nil)
	expectStatus(t, answer, 201)
	id := answer.body["id"].(string)

	page := []byte("<!doctype html><title>Flow report</title>")
	expectStatus(t, callArtifact(t, env.QueryApp, "PATCH", "/artifacts/"+id+"?caption=After", "", page), 400)
	changed := callArtifact(t, env.QueryApp, "PATCH", fmt.Sprintf("/artifacts/%s?caption=After&user_id=%d", id, o.otherUser), "", page)
	expectStatus(t, changed, 200)
	if changed.body["caption"] != "After" || changed.body["content_type"] != "text/html" || changed.body["changed_at"] == nil ||
		changed.body["changed_by_user_id"] != float64(o.otherUser) {
		t.Errorf("Expected the changed row, got %s", changed.raw)
	}
	bigPage := append([]byte("<!doctype html><title>Big flow report</title>"), bytes.Repeat([]byte("<p>step</p>\n"), 5<<20/12)...)
	big := callArtifact(t, env.QueryApp, "PATCH", fmt.Sprintf("/artifacts/%s?user_id=%d", id, o.user), "", bigPage)
	expectStatus(t, big, 200)
	if big.body["byte_size"] != float64(len(bigPage)) {
		t.Errorf("Expected an HTML page of %d bytes, over Fiber's default limit of 4 MiB, got %s", len(bigPage), big.raw)
	}
	gifText := "GIF89a and GIF87a are the two GIF headers.\n\nThis report checks both.\n"
	text := callArtifact(t, env.QueryApp, "PATCH", fmt.Sprintf("/artifacts/%s?text=1&user_id=%d", id, o.user), "", []byte(gifText))
	expectStatus(t, text, 200)
	if text.body["content_type"] != "text/markdown" {
		t.Errorf("Expected text that starts with GIF89a, sent as text, to be Markdown, got %s", text.raw)
	}
	expectStatus(t, callArtifact(t, env.QueryApp, "PATCH", fmt.Sprintf("/artifacts/%s?text=1&user_id=%d", id, o.user), "", []byte("# Text\x00")), 415)
	expectStatus(t, callArtifact(t, env.QueryApp, "DELETE", "/artifacts/"+id, "", nil), 400)
	deleted := callArtifact(t, env.QueryApp, "DELETE", fmt.Sprintf("/artifacts/%s?user_id=%d", id, o.otherUser), "", nil)
	expectStatus(t, deleted, 200)
	if deleted.body["deleted_by_user_id"] != float64(o.otherUser) || deleted.body["deleted_at"] == nil {
		t.Errorf("Expected the row deleted by %d, got %s", o.otherUser, deleted.raw)
	}
	expectStatus(t, callArtifact(t, env.QueryApp, "PATCH", fmt.Sprintf("/artifacts/%s?caption=Again&user_id=%d", id, o.user), "", nil), 410)
}
