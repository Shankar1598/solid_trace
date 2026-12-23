package main_test

import (
	"fmt"
	"io"
	"net/http/httptest"
	"net/url"
	"testing"
)

func artifactPath(projectID int64, sessionID, path string) string {
	return fmt.Sprintf("/api/%d/agent-sessions/%s/artifacts?path=%s", projectID, sessionID, url.QueryEscape(path))
}

func getArtifact(t *testing.T, env *TestEnv, path string) (int, string, string) {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	resp, err := env.QueryApp.Test(req, 10000)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Content-Type"), string(raw)
}

func TestTheArtifactOfAnAgentSession(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()
	o := newAgentOrganization(t, env)
	runSecret, _ := o.rows.apiToken(apiTokenRow{user: o.user, organization: o.organization,
		scopes: []string{"sessions:write", "sessions:read"}, sessionIDs: []string{runSession}})
	png := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR the image"
	firstHalf, secondHalf := "# Report\n\nFixed the total.\n", "## Cause report\n\nThe cart rounded each line.\n"
	for _, u := range []unitUpload{
		{path: "session.jsonl", body: lines("Fix the cart total")},
		{path: "artifacts/cart.png", contentHash: "sha256:png", body: []byte("an old image")},
		{path: "artifacts/cart.png", version: 2, contentHash: "sha256:png2", body: []byte(png)},
		{path: "artifacts/report.md", contentHash: "sha256:md", body: []byte(firstHalf + secondHalf)},
	} {
		u.runID, u.project = "run_details", "shop"
		expectStatus(t, uploadUnit(t, env, runSecret, runSession, u), 200)
	}
	env.ProcessAgentFiles(t)

	t.Run("an Artifact is its highest version, with the type of its name", func(t *testing.T) {
		status, kind, body := getArtifact(t, env, artifactPath(o.project, runSession, "artifacts/cart.png"))
		if status != 200 || kind != "image/png" || body != png {
			t.Fatalf("Expected the second version of the image, got %d %q %q", status, kind, body)
		}
		status, kind, body = getArtifact(t, env, artifactPath(o.project, runSession, "artifacts/report.md"))
		if status != 200 || kind != "text/markdown; charset=utf-8" || body != firstHalf+secondHalf {
			t.Fatalf("Expected artifacts/report.md in full, got %d %q %q", status, kind, body)
		}
	})

	t.Run("a path that is not under artifacts/ is refused, and one that the Agent session does not have is 404", func(t *testing.T) {
		for _, path := range []string{"session.jsonl", "artifacts/../session.jsonl", "artifacts/", "/artifacts/cart.png"} {
			if status, _, body := getArtifact(t, env, artifactPath(o.project, runSession, path)); status != 400 {
				t.Errorf("Expected 400 for %q, got %d %s", path, status, body)
			}
		}
		if status, _, _ := getArtifact(t, env, artifactPath(o.project, runSession, "artifacts/other.png")); status != 404 {
			t.Errorf("Expected 404 for a file that the Agent session does not have, got %d", status)
		}
		if status, _, _ := getArtifact(t, env, artifactPath(o.project, otherSession, "artifacts/cart.png")); status != 404 {
			t.Errorf("Expected 404 for another Agent session, got %d", status)
		}
		if status, _, _ := getArtifact(t, env, artifactPath(o.project+1000, runSession, "artifacts/cart.png")); status != 404 {
			t.Errorf("Expected 404 in another Project, got %d", status)
		}
	})
}
