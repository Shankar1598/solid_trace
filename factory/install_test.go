package factory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestASolidTraceInstallStartsNoDispatcher(t *testing.T) {
	for _, name := range []string{"docker-compose.yml", "event_store.yml", filepath.Join("install"), filepath.Join("setup-gcp")} {
		body, err := os.ReadFile(filepath.Join("..", "deploy", name))
		if err != nil {
			t.Fatal(err)
		}
		if lower := strings.ToLower(string(body)); strings.Contains(lower, "dispatcher") {
			t.Errorf("deploy/%s names the Dispatcher: the factory is off in a SolidTrace install", name)
		}
	}
}
