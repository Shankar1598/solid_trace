package capture

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/solidtrace/cli/agentapi"
)

// countedTokens counts the calls for a token: an upload asks for one
// before it sends.
type countedTokens struct{ calls int }

func (c *countedTokens) Token(context.Context) (string, error) {
	c.calls++
	return "", errors.New("no token in this test")
}

func (c *countedTokens) Refreshed(context.Context, string) (string, error) {
	return "", errors.New("no token in this test")
}

// The offsets of an upload are those of the file on disk, so a Mask that
// changes the length of a unit fails the upload before it sends the unit.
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
