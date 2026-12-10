package signin

import (
	"os"
	"regexp"
	"strconv"
	"testing"
	"time"
)

func consoleNumber(t *testing.T, path, pattern string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(pattern).FindSubmatch(data)
	if m == nil {
		t.Fatalf("%s has no match for %s: point this test at where the value is now", path, pattern)
	}
	n, err := strconv.Atoi(string(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestARepeatedRefreshComesInConsolesReuseWindow(t *testing.T) {
	const token = "../../console/app/models/oauth/token.rb"
	window := time.Duration(consoleNumber(t, token, `REUSE_WINDOW = (\d+)\.seconds`)) * time.Second
	if RepeatWithin >= window {
		t.Fatalf("RepeatWithin (cli/signin/source.go) is %s, but Console gives the same pair again only for %s "+
			"after a refresh token's use (Oauth::Token::REUSE_WINDOW, %s): keep RepeatWithin below it",
			RepeatWithin, window, token)
	}
}

func TestTheBrowserGrantWaitsAsLongAsConsoleKeepsTheApprovalRequest(t *testing.T) {
	const request = "../../console/app/models/oauth/pending_request.rb"
	lasts := time.Duration(consoleNumber(t, request, `LASTS = (\d+)\.minutes`)) * time.Minute
	if BrowserWait != lasts {
		t.Fatalf("BrowserWait (cli/signin/signin.go) is %s, but Console keeps an approval request for %s "+
			"(Oauth::PendingRequest::LASTS, %s): keep them equal", BrowserWait, lasts, request)
	}
}
