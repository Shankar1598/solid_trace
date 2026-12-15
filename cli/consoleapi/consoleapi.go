// Package consoleapi is the client of Console's settings endpoint,
// POST /api/settings/:operation under the Console URL. The endpoint runs
// the MCP tools list_settings, update_setting, list_settings_history,
// get_capture_snippets and send_test_email, and answers their text. Each
// call sends the CLI's version in the User-Agent and the sign-in's access
// token. A 401 gets one refresh of the token and one more try.
package consoleapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Path is where the settings endpoint is under the Console URL.
const Path = "/api/settings/"

const linkSeparator = "\nConsole: "

// Tokens gives the access token (signin.Source).
type Tokens interface {
	Token(ctx context.Context) (string, error)
	Refreshed(ctx context.Context, rejected string) (string, error)
}

// Client calls the settings endpoint at ConsoleURL.
type Client struct {
	ConsoleURL string
	HTTP       *http.Client
	Tokens     Tokens
	// Version is the CLI's version (version.Version).
	Version string
}

// Error is an answer that is not a success.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string {
	switch {
	case e.Status == http.StatusUnauthorized:
		return fmt.Sprintf("Console refused the sign-in (%s): run 'solidtrace login' again", e.Message)
	case e.Code == "insufficient_scope":
		return "this sign-in cannot change settings: run 'solidtrace login' again"
	case e.Message != "":
		return fmt.Sprintf("Console answered %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("Console answered %d", e.Status)
}

// Answer is the text of a tool, with its Console link. Failed is true
// when the tool answered with an error: Text is then the error.
type Answer struct {
	Failed bool
	Text   string
	Link   string
}

// JSON reads the text of the answer into v.
func (a Answer) JSON(v any) error {
	return json.Unmarshal([]byte(a.Text), v)
}

// Call runs the operation (list, update, history, snippets or test_email)
// with arguments, a JSON object. The Organization is the one of the
// sign-in.
func (c *Client) Call(ctx context.Context, operation string, arguments map[string]any) (Answer, error) {
	body, err := json.Marshal(arguments)
	if err != nil {
		return Answer{}, err
	}
	token, err := c.Tokens.Token(ctx)
	if err != nil {
		return Answer{}, err
	}
	resp, err := c.send(ctx, operation, body, token)
	if err != nil {
		return Answer{}, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		if token, err = c.Tokens.Refreshed(ctx, token); err != nil {
			return Answer{}, err
		}
		if resp, err = c.send(ctx, operation, body, token); err != nil {
			return Answer{}, err
		}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return Answer{}, err
	}
	if resp.StatusCode != http.StatusOK {
		var problem struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		_ = json.Unmarshal(data, &problem)
		return Answer{}, &Error{Status: resp.StatusCode, Code: problem.Error, Message: problem.Description}
	}
	var answer struct {
		Error bool   `json:"error"`
		Text  string `json:"text"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return Answer{}, fmt.Errorf("read the answer of Console: %w", err)
	}
	text, link, _ := strings.Cut(answer.Text, linkSeparator)
	return Answer{Failed: answer.Error, Text: text, Link: link}, nil
}

func (c *Client) send(ctx context.Context, operation string, body []byte, token string) (*http.Response, error) {
	if c.ConsoleURL == "" {
		return nil, fmt.Errorf("no Console URL: run 'solidtrace login' again")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.ConsoleURL, "/")+Path+operation,
		bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "solidtrace/"+c.Version)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reach Console at %s: %w", c.ConsoleURL, err)
	}
	return resp, nil
}
