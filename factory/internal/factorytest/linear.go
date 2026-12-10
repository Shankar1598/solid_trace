package factorytest

import (
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/solidtrace/cli/command"
	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/dispatcher"
	"github.com/solidtrace/factory/internal/fakelinear"
)

func (p *Person) LinearCLI(stdin string, args ...string) Result {
	return p.runCLI("", stdin, func(env *command.Env) {
		env.OpenBrowser = p.env.Linear.Browser
		env.LinearAuthorizeURL = p.env.Linear.AuthorizeURL()
	}, args...)
}

func (e *Env) LinearCallbackPort() string {
	e.t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		e.t.Fatal(err)
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	listener.Close()
	e.Linear.Register("http://localhost:" + port + "/callback")
	return port
}

func (e *Env) LinearConnection(name, secret string) string {
	e.t.Helper()
	port := e.LinearCallbackPort()
	r := e.Admin().LinearCLI(fakelinear.ClientSecret+"\n", "connections", "add", "linear", name,
		"--client-id", fakelinear.ClientID, "--port", port, "--dispatcher", e.URL())
	if r.Code != 0 {
		e.t.Fatalf("install the Linear connection %s: exit %d\n%s%s", name, r.Code, r.Stdout, r.Stderr)
	}
	var c dispatcherapi.Connection
	if secret != "" {
		a := e.admin.API("PUT", "/api/v1/connections/"+name+"/webhook-secret", dispatcherapi.SaveWebhookSecret{Secret: secret})
		if a.Status != http.StatusOK {
			e.t.Fatalf("save the webhook secret of %s: %d %s", name, a.Status, a.Body)
		}
		a.JSON(e.t, &c)
	} else {
		a := e.admin.API("GET", "/api/v1/connections", nil)
		var list dispatcherapi.Connections
		a.JSON(e.t, &list)
		for _, each := range list.Connections {
			if each.Name == name {
				c = each
			}
		}
	}
	path, ok := strings.CutPrefix(c.WebhookURL, PublicWebhookURL)
	if !ok || !strings.HasPrefix(path, "/webhooks/linear/") {
		e.t.Fatalf("the connection %s has the webhook URL %q, not one under %s/webhooks/linear/", name, c.WebhookURL,
			PublicWebhookURL)
	}
	return path
}

func (e *Env) Dispatcher() *dispatcher.Dispatcher { return e.current.Load() }

func (e *Env) LinearWebhook(path, secret, delivery, kind, issueID string) Answer {
	e.t.Helper()
	header, body := fakelinear.Webhook(secret, delivery, kind, issueID, e.Clock.Now())
	return e.Webhook(path, header, body)
}
