package forge_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/solidtrace/factory/forge"
)

func TestAnErrorSaysThatTheForgeLimitsTheRateOfRequests(t *testing.T) {
	for _, c := range []struct {
		name              string
		status            int
		header            map[string]string
		message           string
		github, bitbucket bool
	}{
		{name: "a 429", status: http.StatusTooManyRequests, github: true, bitbucket: true},
		{name: "a 403 with no request left", status: http.StatusForbidden, header: map[string]string{"x-ratelimit-remaining": "0"}, github: true},
		{name: "a 403 with Retry-After", status: http.StatusForbidden, header: map[string]string{"Retry-After": "60"}, github: true},
		{name: "a 403 of the secondary rate limit", status: http.StatusForbidden, message: "You have exceeded a secondary rate limit.", github: true},
		{name: "a 403 with requests left", status: http.StatusForbidden, header: map[string]string{"x-ratelimit-remaining": "12"}},
		{name: "a 503 with Retry-After", status: http.StatusServiceUnavailable, header: map[string]string{"Retry-After": "60"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for name, value := range c.header {
					w.Header().Set(name, value)
				}
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(`{"message": "` + c.message + `"}`))
			}))
			defer api.Close()
			for _, f := range []struct {
				forge.Forge
				repository string
				want       bool
			}{
				{&forge.GitHub{APIURL: api.URL}, githubRepository, c.github},
				{&forge.Bitbucket{APIURL: api.URL}, repository, c.bitbucket},
			} {
				_, err := f.PRFacts(context.Background(), f.repository, 4)
				if err == nil || errors.Is(err, forge.ErrRateLimited) != f.want {
					t.Errorf("%s: the error %v is a rate limit: %v, want %v", f.repository, err, !f.want, f.want)
				}
			}
		})
	}
}
