package capture

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/solidtrace/cli/agentapi"
)

type countedTokens struct{ calls int }

func (c *countedTokens) Token(context.Context) (string, error) {
	c.calls++
	return "", errors.New("no token in this test")
}

func (c *countedTokens) Refreshed(context.Context, string) (string, error) {
	return "", errors.New("no token in this test")
}

func TestAMaskThatChangesTheLengthFailsTheUpload(t *testing.T) {
	tokens := &countedTokens{}
	u := &upload{c: &Capturer{API: &agentapi.Client{IngestURL: "http://127.0.0.1:1", Tokens: tokens},
		Mask: func(b []byte) []byte { return append(b, '*') }}}
	_, err := u.send(context.Background(), agentapi.Unit{Path: "a.jsonl", Bytes: []byte("{}\n")})
	if err == nil || !strings.Contains(err.Error(), "the mask changed the length from 3 to 4 bytes") {
		t.Errorf("the upload gave %v, want the mask's length error", err)
	}
	if tokens.calls != 0 {
		t.Errorf("the upload asked for a token %d times, want none: it must stop before it sends", tokens.calls)
	}
}

type fixedTokens struct{}

func (fixedTokens) Token(context.Context) (string, error)             { return "t", nil }
func (fixedTokens) Refreshed(context.Context, string) (string, error) { return "t", nil }

func TestAValueAcrossTheCutOfALongLineOrFileIsMasked(t *testing.T) {
	const value = "lin_api_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	var mu sync.Mutex
	sent := map[string][]byte{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			t.Errorf("gzip: %v", err)
			return
		}
		b, _ := io.ReadAll(zr)
		mu.Lock()
		sent[r.URL.Query().Get("path")] = b
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"path": r.URL.Query().Get("path"), "version": 1,
			"end_offset": 1 << 40, "stored": true})
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	long := bytes.Repeat([]byte("a"), UnitLimit+1000)
	copy(long[UnitLimit-30:], value)
	long[len(long)-1] = '\n'
	whole := "s/" + WrittenWholeFolder + "/mcp.json"
	if err := os.MkdirAll(filepath.Join(dir, "s", WrittenWholeFolder), 0o700); err != nil {
		t.Fatal(err)
	}
	for path, b := range map[string][]byte{"s.jsonl": long, whole: long} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(path)), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	u := &upload{root: dir, in: Input{SessionID: "s"}, server: map[string]agentapi.AgentSessionFile{},
		c: &Capturer{API: &agentapi.Client{IngestURL: srv.URL, HTTP: http.DefaultClient, Tokens: fixedTokens{}},
			Mask: func(b []byte) []byte {
				return bytes.ReplaceAll(b, []byte(value), bytes.Repeat([]byte("*"), len(value)))
			}, Log: t.Logf}}
	if err := u.lines(context.Background(), "s.jsonl"); err != nil {
		t.Fatal(err)
	}
	if err := u.whole(context.Background(), whole, state{}, state{Seen: map[string]seenFile{}}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"s.jsonl", whole} {
		b := sent[path]
		if len(b) != UnitLimit || !bytes.HasSuffix(b, []byte("aaa"+strings.Repeat("*", 30))) {
			t.Errorf("the cut unit of %s has %d bytes and ends with %q, want %d bytes that end with the masked value",
				path, len(b), b[max(0, len(b)-40):], UnitLimit)
		}
	}
}
