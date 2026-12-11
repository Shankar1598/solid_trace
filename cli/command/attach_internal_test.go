package command

import (
	"net/http"
	"net/url"
	"testing"
)

func TestTheCLIRunsAnAttachCommandOnlyFromAnHTTPSALoopbackOrATailnetDispatcher(t *testing.T) {
	for url, want := range map[string]bool{
		"https://dispatcher.example.com":         true,
		"https://192.0.2.10:7600":                true,
		"http://127.0.0.1:7600":                  true,
		"http://127.1.2.3:7600":                  true,
		"http://[::1]:7600":                      true,
		"http://localhost:7600":                  true,
		"http://LocalHost:7600":                  true,
		"http://100.64.0.1:7600":                 true,
		"http://100.127.255.254:7600":            true,
		"http://dispatcher.tail1234.ts.net:7600": true,
		"http://192.0.2.10:7600":                 false,
		"http://100.63.255.255:7600":             false,
		"http://100.128.0.1:7600":                false,
		"http://10.0.0.5:7600":                   false,
		"http://dispatcher.example.com:7600":     false,
		"http://localhost.example.com:7600":      false,
		"http://ts.net.example.com:7600":         false,
		"http://evil-ts.net:7600":                false,
		"http://[::ffff:192.0.2.10]:7600":        false,
		"%zz":                                    false,
	} {
		if got := runsAttachFrom(url, nil); got != want {
			t.Errorf("runsAttachFrom(%q) = %v, want %v", url, got, want)
		}
	}
}

func TestThroughAProxyTheCLIRunsAnAttachCommandOnlyOverHTTPS(t *testing.T) {
	proxy := http.ProxyURL(&url.URL{Scheme: "http", Host: "192.0.2.20:3128"})
	for dispatcherURL, want := range map[string]bool{
		"https://dispatcher.example.com":         true,
		"http://100.64.0.1:7600":                 false,
		"http://dispatcher.tail1234.ts.net:7600": false,
		"http://127.0.0.1:7600":                  false,
	} {
		if got := runsAttachFrom(dispatcherURL, proxy); got != want {
			t.Errorf("through a proxy, runsAttachFrom(%q) = %v, want %v", dispatcherURL, got, want)
		}
	}
}
