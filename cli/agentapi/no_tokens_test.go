package agentapi_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/agentapi"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type fixedToken struct{}

func (fixedToken) Token(context.Context) (string, error)             { return "stk_token", nil }
func (fixedToken) Refreshed(context.Context, string) (string, error) { return "stk_new", nil }

var artifactCalls = map[string]func(ctx context.Context, c *agentapi.Client) error{
	"add": func(ctx context.Context, c *agentapi.Client) error {
		_, err := c.AddArtifact(ctx, "session", "The cart", []byte("# Cart\n"))
		return err
	},
	"change": func(ctx context.Context, c *agentapi.Client) error {
		_, err := c.ChangeArtifact(ctx, "artifact", nil, []byte("# Cart\n"))
		return err
	},
	"delete": func(ctx context.Context, c *agentapi.Client) error {
		_, err := c.DeleteArtifact(ctx, "artifact")
		return err
	},
}

// callWithNoTokens fails the test, and not the test binary, when the client
// cannot work with no Tokens.
func callWithNoTokens(t *testing.T, ctx context.Context, answer transport,
	call func(context.Context, *agentapi.Client) error) error {
	t.Helper()
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("a client with no Tokens panics: %v", p)
		}
	}()
	return call(ctx, &agentapi.Client{IngestURL: "http://agent-socket", HTTP: &http.Client{Transport: answer}, Version: "v1"})
}

func answerOf(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestAClientWithNoTokensSendsNoAuthorizationAndNoSecondCallAfterA401(t *testing.T) {
	for name, call := range artifactCalls {
		t.Run(name, func(t *testing.T) {
			var sent []http.Header
			err := callWithNoTokens(t, context.Background(), func(r *http.Request) (*http.Response, error) {
				sent = append(sent, r.Header)
				return answerOf(http.StatusUnauthorized, `{"error":"no"}`), nil
			}, call)

			var refused *agentapi.Error
			if !errors.As(err, &refused) || refused.Status != http.StatusUnauthorized || refused.Message != "no" {
				t.Errorf("the error is %v, want the 401 with its message", err)
			}
			if len(sent) != 1 {
				t.Fatalf("the client sent %d calls, want 1", len(sent))
			}
			if auth, has := sent[0]["Authorization"]; has {
				t.Errorf("the client sent the Authorization %q, want none", auth)
			}
		})
	}
}

func TestAClientWithNoTokensLeavesTheTimeLimitToItsCaller(t *testing.T) {
	for name, call := range artifactCalls {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			err := callWithNoTokens(t, ctx, func(r *http.Request) (*http.Response, error) {
				if deadline, has := r.Context().Deadline(); has {
					t.Errorf("the call has a limit of %s, want none", time.Until(deadline).Round(time.Second))
				}
				cancel()
				<-r.Context().Done()
				return nil, r.Context().Err()
			}, call)

			if !errors.Is(err, context.Canceled) {
				t.Errorf("the error after the caller stopped is %v, want %v", err, context.Canceled)
			}
		})
	}
}

func TestAnUploadOfAClientWithTokensKeepsItsTimeLimit(t *testing.T) {
	for _, name := range []string{"add", "change"} {
		var limited bool
		c := &agentapi.Client{IngestURL: "http://solidtrace", Tokens: fixedToken{}, Version: "v1",
			HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
				_, limited = r.Context().Deadline()
				if auth := r.Header.Get("Authorization"); auth != "Bearer stk_token" {
					t.Errorf("the %s has the Authorization %q, want the token", name, auth)
				}
				return answerOf(http.StatusOK, `{"id":"artifact"}`), nil
			})}}

		if err := artifactCalls[name](context.Background(), c); err != nil || !limited {
			t.Errorf("the %s has a time limit: %v, error %v; want a limit and no error", name, limited, err)
		}
	}
}
