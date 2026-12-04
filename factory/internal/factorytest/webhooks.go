package factorytest

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/fakeforge"
	"github.com/solidtrace/factory/internal/fakesource"
	"github.com/solidtrace/factory/internal/faketracker"
)

const PublicWebhookURL = "https://factory.example.com"

const reconcileTick = 20 * time.Millisecond

func (e *Env) WebhookConnection(name, secret string) string {
	e.t.Helper()
	return e.WebhookConnectionOf(fakesource.Kind, name, secret)
}

func (e *Env) WebhookConnectionOf(kind, name, secret string) string {
	e.t.Helper()
	if e.admin == nil {
		e.admin = e.PersonIn("factorytest-admin", Organization, "admin")
	}
	a := e.admin.API("PUT", "/api/v1/connections/"+name, dispatcherapi.SaveConnection{Kind: kind,
		Token: "fake-token-" + name})
	if a.Status != http.StatusOK {
		e.t.Fatalf("save the connection %s: %d %s", name, a.Status, a.Body)
	}
	var c dispatcherapi.Connection
	a.JSON(e.t, &c)
	if secret != "" {
		a = e.admin.API("PUT", "/api/v1/connections/"+name+"/webhook-secret", dispatcherapi.SaveWebhookSecret{Secret: secret})
		if a.Status != http.StatusOK {
			e.t.Fatalf("save the webhook secret of %s: %d %s", name, a.Status, a.Body)
		}
		a.JSON(e.t, &c)
	}
	path, ok := strings.CutPrefix(c.WebhookURL, PublicWebhookURL)
	if !ok || !strings.HasPrefix(path, "/webhooks/") {
		e.t.Fatalf("the connection %s has the webhook URL %q, not one under %s/webhooks/", name, c.WebhookURL, PublicWebhookURL)
	}
	return path
}

func (e *Env) Webhook(path string, header http.Header, body []byte) Answer {
	e.t.Helper()
	return e.WebhookRequest("POST", path, header, bytes.NewReader(body))
}

func (e *Env) WebhookRequest(method, path string, header http.Header, body io.Reader) Answer {
	e.t.Helper()
	req, err := http.NewRequest(method, e.WebhookListenerURL()+path, body)
	if err != nil {
		e.t.Fatal(err)
	}
	for name, values := range header {
		req.Header[name] = values
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(resp.Body)
	return Answer{resp.StatusCode, resp.Header, answer}
}

func FakeDelivery(secret, delivery string, body []byte) http.Header {
	h := http.Header{}
	h.Set(fakesource.SignatureHeader, fakesource.Sign(secret, body))
	h.Set(fakesource.DeliveryHeader, delivery)
	h.Set("Content-Type", "application/json")
	return h
}

func (e *Env) TrackerConnection(name, secret string) string {
	e.t.Helper()
	return e.WebhookConnectionOf(faketracker.Kind, name, secret)
}

func (e *Env) TrackerWebhook(path, secret, delivery, ticket string) Answer {
	e.t.Helper()
	header, body := faketracker.Delivery(secret, delivery, ticket)
	return e.Webhook(path, header, body)
}

func (e *Env) ForgeWebhooks(secret string) string {
	e.t.Helper()
	a := e.Admin().API("PUT", "/api/v1/connections/"+ForgeConnection+"/webhook-secret",
		dispatcherapi.SaveWebhookSecret{Secret: secret})
	if a.Status != http.StatusOK {
		e.t.Fatalf("save the webhook secret of %s: %d %s", ForgeConnection, a.Status, a.Body)
	}
	var c dispatcherapi.Connection
	a.JSON(e.t, &c)
	path, ok := strings.CutPrefix(c.WebhookURL, PublicWebhookURL)
	if !ok || !strings.HasPrefix(path, "/webhooks/bitbucket/") {
		e.t.Fatalf("the forge connection has the webhook URL %q, not one under %s/webhooks/bitbucket/",
			c.WebhookURL, PublicWebhookURL)
	}
	return path
}

func (e *Env) ForgeWebhook(path, secret, requestUUID, event string, body []byte) Answer {
	e.t.Helper()
	return e.Webhook(path, fakeforge.Delivery(secret, requestUUID, event, body), body)
}
