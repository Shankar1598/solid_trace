package dispatcher_test

import (
	"testing"

	"github.com/solidtrace/factory/internal/factorytest"
)

func TestPRGateThatTheFirstSaveOfTheSettingsNamesIsStored(t *testing.T) {
	env := factorytest.New(t)
	env.SolidTraceProject("checkout")
	dana := admin(t, env)

	mustCLI(t, dana, "projects", "set", "checkout", "--repository", "bitbucket.org/example/shop", "--pr-gate", "enforce")

	wantPRGate(t, dana, "the first save, of enforce", "enforce")
}
