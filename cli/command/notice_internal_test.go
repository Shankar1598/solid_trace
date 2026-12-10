package command

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/solidtrace/cli/agentapi"
)

func TestTheLoginNoticeSaysWhatConsoleSays(t *testing.T) {
	const notice = "../../console/app/services/capture_notice.rb"
	data, err := os.ReadFile(notice)
	if err != nil {
		t.Fatal(err)
	}
	text := func(name string) string {
		m := regexp.MustCompile(`(?m)^\s*` + name + ` = ((?:"[^"]*"\s*\\\s*\n\s*)*"[^"]*")`).FindSubmatch(data)
		if m == nil {
			t.Fatalf("%s has no %s: point this test at where it is now", notice, name)
		}
		var parts []string
		for _, part := range regexp.MustCompile(`"([^"]*)"`).FindAllSubmatch(m[1], -1) {
			parts = append(parts, string(part[1]))
		}
		return strings.ReplaceAll(strings.Join(parts, ""), "%{organization}", "Acme")
	}
	org := agentapi.Organization{Name: "Acme", Slug: "acme"}
	for _, c := range []struct {
		repositories []string
		want         []string
	}{
		{nil, []string{"NOTHING_UPLOADS"}},
		{[]string{"github.com/acme/shop"}, []string{"UPLOADS", "OTHERS_DO_NOT"}},
	} {
		var out bytes.Buffer
		printNotice(&out, agentapi.CapturedRepositories{Organization: org, Repositories: c.repositories})
		for _, name := range c.want {
			if want := text(name); !strings.Contains(out.String(), want) {
				t.Errorf("printNotice (cli/command/login.go) does not print CaptureNotice::%s (%s), which Console "+
					"shows for the same sign-in:\nwant %q\nin\n%s", name, notice, want, out.String())
			}
		}
	}
}
