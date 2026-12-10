package wrapper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/solidtrace/factory/internal/fakemetadata"
)

func TestGCEsNoticeReadsInstancePreempted(t *testing.T) {
	metadata := fakemetadata.New()
	defer metadata.Close()
	notice := newGCENotice(metadata.URL("vm-1"), &bytes.Buffer{})

	if preempted, err := notice.Preempted(context.Background()); err != nil || preempted {
		t.Fatalf("before the preemption: %v, %v", preempted, err)
	}
	metadata.Preempt("vm-1")
	if preempted, err := notice.Preempted(context.Background()); err != nil || !preempted {
		t.Fatalf("after the preemption: %v, %v", preempted, err)
	}
}

func TestGCEsNoticeWaitsForAChangeAndReturnsAtThePreemption(t *testing.T) {
	metadata := fakemetadata.New()
	defer metadata.Close()
	notice := newGCENotice(metadata.URL("vm-1"), &bytes.Buffer{})
	done := make(chan error, 1)
	go func() { done <- notice.Wait(context.Background()) }()

	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, waits := metadata.Requests("vm-1"); waits > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the notice did not wait for a change")
		}
	}
	select {
	case err := <-done:
		t.Fatalf("Wait returned before the preemption: %v", err)
	default:
	}
	metadata.Preempt("vm-1")
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Wait: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Wait did not return at the preemption")
	}
}

func TestGCEsNoticeAsksAgainAfterATimeoutAndAfterAnError(t *testing.T) {
	metadata := fakemetadata.New()
	defer metadata.Close()
	target, _ := url.Parse(metadata.URL("vm-1"))
	target.Path = ""
	proxy := httputil.NewSingleHostReverseProxy(target)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 2 {
			http.Error(w, "the metadata server is busy", http.StatusServiceUnavailable)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer server.Close()
	var log bytes.Buffer
	notice := newGCENotice(server.URL+"/vm-1/computeMetadata/v1/", &log)
	notice.retry, notice.waitFor = 10*time.Millisecond, time.Second
	done := make(chan error, 1)
	go func() { done <- notice.Wait(context.Background()) }()

	for deadline := time.Now().Add(10 * time.Second); calls.Load() < 5; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d calls in 10 s, want a wait again after the error and after a timeout", calls.Load())
		}
	}
	metadata.Preempt("vm-1")
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Wait: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Wait did not return at the preemption")
	}
	if !strings.Contains(log.String(), "503") || !strings.Contains(log.String(), "answers again") {
		t.Errorf("the wrapper's output:\n%s", log.String())
	}
}

func TestGCEsNoticeUsesNoProxy(t *testing.T) {
	notice := newGCENotice(defaultMetadataURL, &bytes.Buffer{})
	transport, ok := notice.metadata.http.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("the Machine notice client's transport is %T", notice.metadata.http.Transport)
	}
	if transport.Proxy != nil {
		t.Error("the Machine notice client can send its reads through the proxy of the wrapper's environment")
	}
}

func TestNoNoticeWaitsUntilTheEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := (noNotice{}).Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Wait: %v", err)
	}
}

func TestTheZoneIsTheLastPartOfInstanceZoneOnGCEAndEmptyOtherwise(t *testing.T) {
	metadata := fakemetadata.New()
	defer metadata.Close()
	var log bytes.Buffer
	gce := config{machineNotice: noticeGCE, metadataURL: metadata.URL("vm-1")}
	if got := machineZone(context.Background(), gce, &log, 0); got != fakemetadata.Zone || log.Len() != 0 {
		t.Errorf("on GCE the zone is %q (%s), want %q", got, log.String(), fakemetadata.Zone)
	}
	if got := machineZone(context.Background(), config{machineNotice: noticeNone, metadataURL: metadata.URL("vm-1")}, &log, 0); got != "" {
		t.Errorf("with no Machine notice the zone is %q, want none", got)
	}

	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer down.Close()
	gce.metadataURL = down.URL
	if got := machineZone(context.Background(), gce, &log, 0); got != "" ||
		strings.Count(log.String(), "\n") != 1 || !strings.Contains(log.String(), "503") {
		t.Errorf("with a metadata server that fails the zone is %q, and the log:\n%s", got, log.String())
	}

	log.Reset()
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body>Welcome</body></html>")
	}))
	defer page.Close()
	gce.metadataURL = page.URL
	if got := machineZone(context.Background(), gce, &log, 0); got != "" || strings.Count(log.String(), "\n") != 1 {
		t.Errorf("with a 200 answer that is an HTML page the zone is %q, and the log:\n%s", got, log.String())
	}
}

func TestTheZoneReadTriesAgainAfterAFailureAndThenGivesNoZone(t *testing.T) {
	var mu sync.Mutex
	reads, failures := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if reads++; reads <= failures {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, "projects/123456789/zones/"+fakemetadata.Zone)
	}))
	defer server.Close()
	gce := config{machineNotice: noticeGCE, metadataURL: server.URL}
	for _, c := range []struct {
		failures, reads int
		want            string
	}{
		{zoneTries - 1, zoneTries, fakemetadata.Zone},
		{zoneTries, zoneTries, ""},
	} {
		mu.Lock()
		reads, failures = 0, c.failures
		mu.Unlock()
		var log bytes.Buffer
		got := machineZone(context.Background(), gce, &log, time.Millisecond)
		mu.Lock()
		n := reads
		mu.Unlock()
		if got != c.want || n != c.reads || (c.want == "") != (log.Len() > 0) {
			t.Errorf("with %d failed reads: the zone is %q after %d reads, and the log:\n%s\nwant %q after %d reads",
				c.failures, got, n, log.String(), c.want, c.reads)
		}
	}
}
