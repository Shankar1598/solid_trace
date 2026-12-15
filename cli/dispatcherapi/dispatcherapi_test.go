package dispatcherapi_test

import (
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

func TestAModelIsAnAliasOrAModelIDThatTheHarnessDoesNotReadAsAFlag(t *testing.T) {
	const problem = "model must be a model alias, such as opus, or a model id, such as claude-opus-5-5, not "
	for _, c := range []struct{ model, want string }{
		{"opus", ""},
		{"claude-opus-5-5[1m]", ""},
		{"claude-opus-4-1@20250805", ""},
		{"arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/abc", ""},
		{"-opus", problem + `"-opus"`},
		{"--dangerously-skip-permissions", problem + `"--dangerously-skip-permissions"`},
		{"opus high", problem + `"opus high"`},
		{"", problem + `""`},
	} {
		if got := dispatcherapi.ModelProblem(c.model); got != c.want {
			t.Errorf("ModelProblem(%q) = %q, want %q", c.model, got, c.want)
		}
	}
}

func TestAnEffortIsOneOfTheEffortsOfTheHarness(t *testing.T) {
	for _, effort := range []string{"low", "medium", "high", "xhigh", "max"} {
		if got := dispatcherapi.EffortProblem(effort); got != "" {
			t.Errorf("EffortProblem(%q) = %q, want none", effort, got)
		}
	}
	for effort, want := range map[string]string{
		"huge": `effort must be one of low, medium, high, xhigh, max, not "huge"`,
		"High": `effort must be one of low, medium, high, xhigh, max, not "High"`,
		"":     `effort must be one of low, medium, high, xhigh, max, not ""`,
	} {
		if got := dispatcherapi.EffortProblem(effort); got != want {
			t.Errorf("EffortProblem(%q) = %q, want %q", effort, got, want)
		}
	}
}
