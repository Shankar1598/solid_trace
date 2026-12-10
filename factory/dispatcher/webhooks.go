package dispatcher

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type WebhookKind interface {
	Kind() string
	// Signature gives the bytes that the sender signs with HMAC-SHA256
	// and the signature that the delivery carries, from the headers and
	// the raw body. It must not parse the body: the Dispatcher parses
	// nothing before it verifies the signature.
	Signature(header http.Header, body []byte) (message, signature []byte, err error)
	// Delivery parses a verified delivery. ErrStaleDelivery refuses a
	// delivery whose time is outside the kind's window (401); another
	// error refuses a body that the kind cannot read (400).
	Delivery(header http.Header, body []byte, now time.Time) (Delivery, error)
	// Reconcile reads the current state of the entity ("" is each
	// entity of the connection) from the connection's API and acts on
	// it. It gives the entities where it found a change and acted, in the
	// form of Delivery's Entity. It must be safe to run again.
	Reconcile(ctx context.Context, source WebhookSource, entity string) (changed []string, err error)
	Backstop(source WebhookSource) time.Duration
}

type Delivery struct {
	ID      string
	Entity  string
	Ignored bool
}

type WebhookSource struct {
	ID, Name, Kind                   string
	Token                            string
	LastWebhook                      time.Time
	organizationID, organizationSlug string
	hasSecret                        bool
}

var ErrStaleDelivery = errors.New("the delivery's time is outside the window")

const (
	MaxWebhookBody       = 1 << 20
	WebhookRateLimit     = 120
	maxDeliveryID        = 256
	reconcileTimeout     = 5 * time.Minute
	defaultReconcileTick = time.Second
)

var webhookPart = regexp.MustCompile(`^[a-z0-9]{1,64}$`)

func webhookPath(kind, id string) string { return "/webhooks/" + kind + "/" + id }

func (d *Dispatcher) WebhookHandler() http.Handler { return http.HandlerFunc(d.webhook) }

func (d *Dispatcher) webhook(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(r.URL.Path, "/")
	if r.Method != http.MethodPost || len(parts) != 4 || parts[0] != "" || parts[1] != "webhooks" ||
		!webhookPart.MatchString(parts[2]) || !webhookPart.MatchString(parts[3]) {
		writeProblem(w, http.StatusNotFound, "no such path")
		return
	}
	if parts[2] == genericKind {
		d.genericWebhook(w, r, parts[3])
		return
	}
	kind := d.kinds[parts[2]]
	if kind == nil {
		writeProblem(w, http.StatusNotFound, "no such path")
		return
	}
	source, secret, err := d.store.webhookSource(parts[3])
	if errors.Is(err, errNotFound) || (err == nil && source.Kind != kind.Kind()) {
		writeProblem(w, http.StatusNotFound, "no such path")
		return
	}
	if err != nil {
		d.serverError(w, "read the connection", err)
		return
	}
	body, ok := readWebhookBody(w, r)
	if !ok {
		return
	}
	if setup, ok := setupOf(kind); ok {
		if token, ok := setup.setupToken(r.Header, body); ok {
			d.webhookSetup(w, source, token)
			return
		}
	}
	if !verified(kind, secret, r.Header, body) {
		writeProblem(w, http.StatusUnauthorized, "the webhook has no valid signature")
		return
	}
	now := d.now().UTC()
	if wait, ok := d.webhookLimits.take(source.ID, now); !ok {
		w.Header().Set("Retry-After", retryAfter(wait))
		writeProblem(w, http.StatusTooManyRequests, "this connection sent more than "+
			strconv.Itoa(WebhookRateLimit)+" webhooks in a minute")
		return
	}
	delivery, err := kind.Delivery(r.Header, body, now)
	if errors.Is(err, ErrStaleDelivery) {
		writeProblem(w, http.StatusUnauthorized, err.Error())
		return
	}
	if err != nil || delivery.ID == "" || len(delivery.ID) > maxDeliveryID {
		writeProblem(w, http.StatusBadRequest, "the Dispatcher could not read the webhook's delivery id and entity")
		return
	}
	fresh, err := d.store.keepDelivery(source.ID, delivery.ID, now)
	if err != nil {
		d.serverError(w, "keep the webhook", err)
		return
	}
	if delivery.Ignored {
		fresh = false
	}
	if fresh {
		d.reconciles.add(reconcileJob{source: source.ID, entity: delivery.Entity, announced: true}, now)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"queued": fresh})
}

type webhookSetupKind interface {
	setupToken(header http.Header, body []byte) (string, bool)
}

func setupOf(kind WebhookKind) (webhookSetupKind, bool) {
	if t, ok := kind.(trackerKind); ok {
		setup, ok := t.Tracker.(webhookSetupKind)
		return setup, ok
	}
	setup, ok := kind.(webhookSetupKind)
	return setup, ok
}

func (d *Dispatcher) webhookSetup(w http.ResponseWriter, source WebhookSource, token string) {
	if wait, ok := d.setupLimits.take(source.ID, d.now().UTC()); !ok {
		w.Header().Set("Retry-After", retryAfter(wait))
		writeProblem(w, http.StatusTooManyRequests, "this connection sent more than "+
			strconv.Itoa(WebhookRateLimit)+" webhooks in a minute")
		return
	}
	d.log.Info("the "+source.Kind+" connection "+source.Name+" got the verification token of a webhook "+
		"subscription: paste it into "+source.Kind+" to verify the subscription, and save it with "+
		"'solidtrace connections webhook-secret "+source.Name+"'",
		"organization", source.organizationSlug, "connection", source.Name, "verification_token", token)
	writeJSON(w, http.StatusOK, map[string]bool{"queued": false})
}

func verified(kind WebhookKind, secret []byte, header http.Header, body []byte) bool {
	if len(secret) == 0 {
		return false
	}
	message, signature, err := kind.Signature(header, body)
	if err != nil || len(signature) == 0 {
		return false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(message)
	return hmac.Equal(mac.Sum(nil), signature)
}

type webhookLimits struct {
	mu      sync.Mutex
	windows map[string]webhookWindow
}

type webhookWindow struct {
	start time.Time
	count int
}

func (l *webhookLimits) take(connectionID string, now time.Time) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	window := l.windows[connectionID]
	if now.Sub(window.start) >= time.Minute || now.Before(window.start) {
		window = webhookWindow{start: now}
	}
	if window.count >= WebhookRateLimit {
		return max(window.start.Add(time.Minute).Sub(now), time.Second), false
	}
	window.count++
	l.windows[connectionID] = window
	return 0, true
}

type reconcileJob struct {
	source, entity string
	announced      bool
	backstop       bool
	queuedAt       time.Time
}

func (j reconcileJob) key() string { return j.source + "\x00" + j.entity }

type reconcileQueue struct {
	mu           sync.Mutex
	order        []string
	pending      map[string]reconcileJob
	announcedAt  map[string]time.Time
	reconciledAt map[string]time.Time
	wake         chan struct{}
}

func newReconcileQueue() *reconcileQueue {
	return &reconcileQueue{pending: map[string]reconcileJob{}, announcedAt: map[string]time.Time{},
		reconciledAt: map[string]time.Time{}, wake: make(chan struct{}, 1)}
}

func (q *reconcileQueue) add(job reconcileJob, now time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	key := job.key()
	if job.announced {
		q.announcedAt[key] = now
	}
	if queued, ok := q.pending[key]; ok {
		queued.backstop = queued.backstop && job.backstop
		q.pending[key] = queued
	} else {
		job.queuedAt = now
		q.pending[key] = job
		q.order = append(q.order, key)
	}
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *reconcileQueue) next() (reconcileJob, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.order) == 0 {
		return reconcileJob{}, false
	}
	key := q.order[0]
	q.order = q.order[1:]
	job := q.pending[key]
	delete(q.pending, key)
	return job, true
}

func (q *reconcileQueue) reconciled(job reconcileJob, changed []string) []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	for key, at := range q.announcedAt {
		if job.queuedAt.Sub(at) > 24*time.Hour {
			delete(q.announcedAt, key)
		}
	}
	since, ok := q.reconciledAt[job.source]
	if !ok || since.After(job.queuedAt) {
		since = job.queuedAt
	}
	if job.queuedAt.After(q.reconciledAt[job.source]) {
		q.reconciledAt[job.source] = job.queuedAt
	}
	if whole, ok := q.announcedAt[job.source+"\x00"]; ok && !whole.Before(since) {
		return nil
	}
	var left []string
	for _, entity := range changed {
		at, ok := q.announcedAt[job.source+"\x00"+entity]
		if !ok || at.Before(since) {
			left = append(left, entity)
		}
	}
	return left
}

func (d *Dispatcher) reconcileLoop(ctx context.Context) {
	for {
		for {
			job, ok := d.reconciles.next()
			if !ok {
				break
			}
			d.reconcile(ctx, job)
			if ctx.Err() != nil {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-d.reconciles.wake:
		}
	}
}

func (d *Dispatcher) reconcile(ctx context.Context, job reconcileJob) {
	source, err := d.store.withToken(job.source)
	if errors.Is(err, errNotFound) {
		return
	}
	if err != nil {
		d.log.Error("could not read a connection to reconcile", "connection.id", job.source, "error", err)
		return
	}
	kind := d.kinds[source.Kind]
	if kind == nil {
		return
	}
	stepCtx, cancel := context.WithTimeout(ctx, reconcileTimeout)
	changed, err := kind.Reconcile(stepCtx, source, job.entity)
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			d.log.Warn("a reconcile step failed; the next backstop runs it again", "connection", source.Name,
				"kind", source.Kind, "entity", job.entity, "error", err)
		}
		return
	}
	if job.entity != "" {
		return
	}
	missed := d.reconciles.reconciled(job, changed)
	if job.backstop && source.hasSecret && len(missed) > 0 {
		last := "never"
		if !source.LastWebhook.IsZero() {
			last = source.LastWebhook.Format(time.RFC3339)
		}
		d.warn("the backstop of the connection "+source.Name+" found a change that no webhook announced "+
			"(last webhook: "+last+")",
			"organization", source.organizationSlug, "factory.connection", source.Name, "factory.connection_kind", source.Kind,
			"factory.entities", strings.Join(missed, ", "), "factory.last_webhook_at", last)
	}
}

func (d *Dispatcher) backstopLoop(ctx context.Context, tick time.Duration) {
	due := map[string]time.Time{}
	for {
		d.queueDue(due)
		select {
		case <-ctx.Done():
			return
		case <-time.After(tick):
		}
	}
}

func (d *Dispatcher) queueDue(due map[string]time.Time) {
	sources, err := d.store.webhookSources()
	if err != nil {
		d.log.Error("could not read the connections for the backstop", "error", err)
		return
	}
	now := d.now().UTC()
	for _, source := range sources {
		kind := d.kinds[source.Kind]
		if kind == nil {
			continue
		}
		at, seen := due[source.ID]
		if seen && now.Before(at) {
			continue
		}
		due[source.ID] = now.Add(cmp.Or(kind.Backstop(source), 5*time.Minute))
		d.reconciles.add(reconcileJob{source: source.ID, backstop: seen}, now)
	}
}
