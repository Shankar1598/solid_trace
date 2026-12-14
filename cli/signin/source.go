package signin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/solidtrace/cli/credentials"
	"github.com/solidtrace/cli/dispatcherapi"
)

const ExpiryMargin = time.Minute

const RepeatWithin = 40 * time.Second

var refused = map[string]bool{"invalid_grant": true, "invalid_client": true, "unauthorized_client": true}

type Source struct {
	Store  credentials.Store
	Client *Client
	// TokenFile is the sign-in file of a dev environment
	// (dispatcherapi.EnvTokenFile). When it is set, the Source signs in
	// with its fixed token and does not read the Store.
	TokenFile string
}

func (s *Source) Credentials() (credentials.Credentials, error) {
	if s.TokenFile != "" {
		return readTokenFile(s.TokenFile)
	}
	c, err := s.Store.Load()
	if err != nil {
		return c, err
	}
	if !c.SignedIn() {
		return c, fmt.Errorf("not signed in to %s: %w", c.InstanceURL, ErrSignInAgain)
	}
	return c, nil
}

func (s *Source) Token(ctx context.Context) (string, error) {
	c, err := s.Credentials()
	if err != nil {
		return "", err
	}
	if c.Fixed || s.live(c) {
		return c.AccessToken, nil
	}
	return s.Refreshed(ctx, c.AccessToken)
}

func (s *Source) Refreshed(ctx context.Context, rejected string) (string, error) {
	if s.TokenFile != "" {
		return "", fmt.Errorf("SolidTrace refused the sign-in of this dev environment (%s): it ends with the dev "+
			"environment, and when its starter turns off Sign in my Dev environments in Console: %w",
			s.TokenFile, ErrSignInAgain)
	}
	unlock, err := s.Store.Lock(ctx)
	if err != nil {
		return "", err
	}
	defer unlock()

	c, err := s.Credentials()
	if err != nil {
		return "", err
	}
	if c.AccessToken != rejected && s.live(c) {
		return c.AccessToken, nil
	}
	start := s.Client.Now()
	tokens, err := s.Client.Refresh(ctx, c.TokenEndpoint, c.RefreshToken, c.Resource)
	if noAnswer(err) && ctx.Err() == nil && s.Client.Now().Sub(start) < RepeatWithin {
		tokens, err = s.Client.Refresh(ctx, c.TokenEndpoint, c.RefreshToken, c.Resource)
	}
	var oauthErr *Error
	if errors.As(err, &oauthErr) && refused[oauthErr.Code] {
		c.AccessToken, c.RefreshToken, c.AccessTokenExpiresAt = "", "", time.Time{}
		if saveErr := s.Store.Save(c); saveErr != nil {
			return "", saveErr
		}
		return "", fmt.Errorf("%s refused the sign-in (%v): %w", c.InstanceURL, err, ErrSignInAgain)
	}
	if err != nil {
		return "", fmt.Errorf("refresh the sign-in at %s: %w", c.InstanceURL, err)
	}
	c.AccessToken, c.RefreshToken, c.AccessTokenExpiresAt = tokens.AccessToken, tokens.RefreshToken, tokens.ExpiresAt
	if tokens.Scope != "" {
		c.Scope = tokens.Scope
	}
	if err := s.Store.Save(c); err != nil {
		return "", fmt.Errorf("keep the new tokens in %s: %v: %w", s.Store.Path(), err, ErrSignInAgain)
	}
	return c.AccessToken, nil
}

// readTokenFile reads the sign-in file of a dev environment.
func readTokenFile(path string) (credentials.Credentials, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return credentials.Credentials{}, fmt.Errorf("read the sign-in of this dev environment (%s): %w",
			dispatcherapi.EnvTokenFile, err)
	}
	var f dispatcherapi.DevEnvironmentToken
	if err := json.Unmarshal(b, &f); err != nil || f.URL == "" || f.IngestURL == "" || f.Token == "" {
		return credentials.Credentials{}, fmt.Errorf("the sign-in of this dev environment (%s) is not valid: %v",
			path, err)
	}
	return credentials.Credentials{InstanceURL: f.URL, IngestURL: f.IngestURL, AccessToken: f.Token,
		AccessTokenExpiresAt: f.ExpiresAt, Organization: &credentials.Organization{Name: f.Organization,
			Slug: f.Organization}, Person: f.Person, Fixed: true}, nil
}

func noAnswer(err error) bool {
	if err == nil {
		return false
	}
	var oauthErr *Error
	if errors.As(err, &oauthErr) {
		return oauthErr.Status >= 500
	}
	var status *StatusError
	if errors.As(err, &status) {
		return status.Status >= 500
	}
	return true
}

func (s *Source) live(c credentials.Credentials) bool {
	return c.AccessToken != "" && s.Client.Now().Add(ExpiryMargin).Before(c.AccessTokenExpiresAt)
}
