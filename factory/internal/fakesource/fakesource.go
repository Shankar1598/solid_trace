package fakesource

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/solidtrace/factory/dispatcher"
)

const Kind = "fake"

const OtherKind = "fakeother"

const (
	SignatureHeader = "Fake-Signature"
	DeliveryHeader  = "Fake-Delivery"
)

const Backstop = 5 * time.Minute

const Window = 60 * time.Second

type Body struct {
	Entity    string `json:"entity"`
	Timestamp int64  `json:"timestamp,omitempty"`
	Padding   string `json:"padding,omitempty"`
}

type Reconcile struct {
	Connection string
	Entity     string
	Acted      []string
	Failed     bool
}

type Source struct {
	mu         sync.Mutex
	changes    []change
	reconciles []Reconcile
	held       chan struct{}
	changed    chan struct{}
	fail       int
}

func New() *Source { return &Source{changed: make(chan struct{})} }

func (s *Source) Change(connection, entity string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := change{connection, entity}
	if !slices.Contains(s.changes, c) {
		s.changes = append(s.changes, c)
	}
}

type change struct{ connection, entity string }

func (s *Source) Reconciles() []Reconcile {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.reconciles)
}

func (s *Source) WaitFor(match func(Reconcile) bool) (Reconcile, bool) {
	deadline := time.After(10 * time.Second)
	for {
		s.mu.Lock()
		changed, reconciles := s.changed, slices.Clone(s.reconciles)
		s.mu.Unlock()
		for _, r := range reconciles {
			if match(r) {
				return r, true
			}
		}
		select {
		case <-changed:
		case <-deadline:
			return Reconcile{}, false
		}
	}
}

func (s *Source) Hold() (release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := make(chan struct{})
	s.held = held
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			if s.held == held {
				s.held = nil
			}
			s.mu.Unlock()
			close(held)
		})
	}
}

func (s *Source) FailNext(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail = n
}

var ErrFailed = errors.New("the fake source's API failed")

func Sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func (s *Source) WebhookKind() dispatcher.WebhookKind { return kind{s, Kind} }

func (s *Source) OtherWebhookKind() dispatcher.WebhookKind { return kind{s, OtherKind} }

type kind struct {
	s    *Source
	name string
}

func (k kind) Kind() string { return k.name }

func (kind) Signature(header http.Header, body []byte) ([]byte, []byte, error) {
	value, ok := strings.CutPrefix(header.Get(SignatureHeader), "sha256=")
	if !ok {
		return nil, nil, errors.New("no sha256 signature")
	}
	signature, err := hex.DecodeString(value)
	return body, signature, err
}

func (kind) Delivery(header http.Header, body []byte, now time.Time) (dispatcher.Delivery, error) {
	var b Body
	if err := json.Unmarshal(body, &b); err != nil {
		return dispatcher.Delivery{}, err
	}
	if b.Timestamp != 0 {
		if age := now.Sub(time.UnixMilli(b.Timestamp)); age > Window || age < -Window {
			return dispatcher.Delivery{}, dispatcher.ErrStaleDelivery
		}
	}
	return dispatcher.Delivery{ID: header.Get(DeliveryHeader), Entity: b.Entity}, nil
}

func (k kind) Reconcile(ctx context.Context, source dispatcher.WebhookSource, entity string) ([]string, error) {
	s := k.s
	s.mu.Lock()
	held := s.held
	s.mu.Unlock()
	if held != nil {
		select {
		case <-held:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() {
		close(s.changed)
		s.changed = make(chan struct{})
	}()
	if s.fail > 0 {
		s.fail--
		s.reconciles = append(s.reconciles, Reconcile{Connection: source.Name, Entity: entity, Failed: true})
		return nil, ErrFailed
	}
	var acted []string
	var left []change
	for _, c := range s.changes {
		if c.connection == source.Name && (entity == "" || c.entity == entity) {
			acted = append(acted, c.entity)
		} else {
			left = append(left, c)
		}
	}
	s.changes = left
	s.reconciles = append(s.reconciles, Reconcile{Connection: source.Name, Entity: entity, Acted: acted})
	return acted, nil
}

func (kind) Backstop(dispatcher.WebhookSource) time.Duration { return Backstop }
