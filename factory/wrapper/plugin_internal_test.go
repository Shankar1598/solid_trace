package wrapper

import (
	"os"
	"regexp"
	"testing"
)

func TestTheWrapperInstallsThePluginFromTheFolderThatTheImageRecipeMakes(t *testing.T) {
	recipe, err := os.ReadFile("../image/agent-vm.sh")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^plugin_marketplace=(\S+)$`).FindSubmatch(recipe)
	if m == nil {
		t.Fatal("no plugin_marketplace in factory/image/agent-vm.sh")
	}
	if got := string(m[1]); got != defaultPluginMarketplace {
		t.Errorf("the image recipe puts the marketplace in %s, but the wrapper installs the plugin from %s", got,
			defaultPluginMarketplace)
	}
}
