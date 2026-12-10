package fakemetadata

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Server struct {
	server *httptest.Server

	mu       sync.Mutex
	machines map[string]*machine
}

type machine struct {
	preempted bool
	etag      int
	changed   chan struct{}
	reads     int
	waits     int
}

func New() *Server {
	s := &Server{machines: map[string]*machine{}}
	s.server = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

func (s *Server) Close() { s.server.Close() }

func (s *Server) URL(name string) string { return s.server.URL + "/" + name + "/computeMetadata/v1/" }

func (s *Server) machine(name string) *machine {
	m, ok := s.machines[name]
	if !ok {
		m = &machine{etag: 1, changed: make(chan struct{})}
		s.machines[name] = m
	}
	return m
}

func (s *Server) Preempt(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.machine(name)
	if m.preempted {
		return
	}
	m.preempted = true
	m.etag++
	close(m.changed)
	m.changed = make(chan struct{})
}

func (s *Server) Requests(name string) (reads, waits int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.machine(name)
	return m.reads, m.waits
}

func (m *machine) value() (string, string) {
	v := "FALSE"
	if m.preempted {
		v = "TRUE"
	}
	return v, strconv.Itoa(m.etag)
}

// Zone is the zone of each machine, as instance/zone gives it.
const Zone = "us-central1-a"

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	name, path, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if !ok || r.Method != http.MethodGet ||
		(path != "computeMetadata/v1/instance/preempted" && path != "computeMetadata/v1/instance/zone") {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get("Metadata-Flavor") != "Google" {
		http.Error(w, "Missing Metadata-Flavor:Google header.", http.StatusForbidden)
		return
	}
	if path == "computeMetadata/v1/instance/zone" {
		w.Header().Set("Metadata-Flavor", "Google")
		w.Write([]byte("projects/123456789/zones/" + Zone))
		return
	}
	q := r.URL.Query()
	wait := q.Get("wait_for_change") == "true"
	s.mu.Lock()
	m := s.machine(name)
	m.reads++
	if wait {
		m.waits++
	}
	value, etag := m.value()
	changed := m.changed
	s.mu.Unlock()
	if wait && (q.Get("last_etag") == "" || q.Get("last_etag") == etag) {
		timeout := 60 * time.Second
		if sec, err := strconv.Atoi(q.Get("timeout_sec")); err == nil && sec > 0 {
			timeout = time.Duration(sec) * time.Second
		}
		select {
		case <-changed:
		case <-time.After(timeout):
		case <-r.Context().Done():
			return
		}
		s.mu.Lock()
		value, etag = m.value()
		s.mu.Unlock()
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Metadata-Flavor", "Google")
	w.Header().Set("Content-Type", "application/text")
	w.Write([]byte(value))
}
