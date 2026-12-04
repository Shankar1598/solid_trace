package factorytest

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync"
)

const IngestHost = "ingest.solidtrace.test"

type Proxy struct {
	server *httptest.Server
	mu     sync.Mutex
	urls   []string
}

func (p *Proxy) URL() string { return p.server.URL }

func (p *Proxy) Requests() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.urls...)
}

func ThroughProxy(e *Env) {
	target, err := url.Parse(e.SolidTrace.URL())
	if err != nil {
		e.t.Fatal(err)
	}
	forward := httputil.NewSingleHostReverseProxy(target)
	p := &Proxy{}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.urls = append(p.urls, r.URL.String())
		p.mu.Unlock()
		if r.URL.Hostname() != IngestHost {
			http.Error(w, "the proxy allows only "+IngestHost, http.StatusForbidden)
			return
		}
		forward.ServeHTTP(w, r)
	}))
	e.t.Cleanup(p.server.Close)
	e.Proxy = p
	e.Config.SolidTraceIngestURL = "http://" + IngestHost + ":" + target.Port()
}
