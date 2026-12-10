package wrapper

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

type machineNotice interface {
	Wait(ctx context.Context) error
	Preempted(ctx context.Context) (bool, error)
}

const (
	noticeGCE  = "gce"
	noticeNone = "none"
)

const defaultMetadataURL = "http://metadata.google.internal/computeMetadata/v1/"

type noNotice struct{}

func (noNotice) Wait(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func (noNotice) Preempted(context.Context) (bool, error) { return false, nil }

type metadataClient struct {
	base string
	http *http.Client
}

func newMetadataClient(metadataURL string) metadataClient {
	if !strings.HasSuffix(metadataURL, "/") {
		metadataURL += "/"
	}
	direct := http.DefaultTransport.(*http.Transport).Clone()
	// The metadata server is on the machine's own link: never a proxy.
	direct.Proxy = nil
	return metadataClient{base: metadataURL, http: &http.Client{Transport: direct}}
}

const metadataWait = 5 * time.Second

func (m metadataClient) get(ctx context.Context, path string, query url.Values, limit time.Duration) (value, etag string,
	err error) {
	target := m.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Metadata-Flavor", "Google")
	resp, err := m.http.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if err != nil {
		return "", "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("the metadata server answered %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return strings.TrimSpace(string(body)), resp.Header.Get("ETag"), nil
}

const (
	zoneTries = 4
	zoneRetry = 2 * time.Second
)

// machineZone reads instance/zone (projects/<number>/zones/<zone>), with
// zoneTries tries retry apart. It gives "" when each try fails, and for a
// zone that is not a dispatcherapi.PlaceName, because the Dispatcher
// refuses a task call with that zone.
func machineZone(ctx context.Context, cfg config, log io.Writer, retry time.Duration) string {
	if cfg.machineNotice != noticeGCE {
		return ""
	}
	metadata := newMetadataClient(cfg.metadataURL)
	var value string
	var err error
	for try := 1; ; try++ {
		value, _, err = metadata.get(ctx, "instance/zone", nil, metadataWait)
		if err == nil || try == zoneTries || ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(retry):
		}
	}
	zone := value[strings.LastIndexByte(value, '/')+1:]
	if err == nil && !dispatcherapi.PlaceName(zone) {
		err = fmt.Errorf("instance/zone %.80q has no zone name at its end", value)
	}
	if err != nil {
		fmt.Fprintf(log, "wrapper: the machine's zone: %v (the attach command has no zone)\n", err)
		return ""
	}
	return zone
}

// gceNotice is GCE's instance/preempted: TRUE when the machine will be
// taken back. Wait reads it one time, then waits for a change with
// wait_for_change, and asks again after a timeout or an error.
type gceNotice struct {
	metadata metadataClient
	log      io.Writer
	retry    time.Duration
	waitFor  time.Duration
}

const preemptedPath = "instance/preempted"

func newGCENotice(metadataURL string, log io.Writer) *gceNotice {
	return &gceNotice{metadata: newMetadataClient(metadataURL), log: log, retry: 5 * time.Second, waitFor: 60 * time.Second}
}

func (g *gceNotice) read(ctx context.Context, wait bool, etag string) (preempted bool, newETag string, err error) {
	var q url.Values
	limit := metadataWait
	if wait {
		q = url.Values{"wait_for_change": {"true"}, "timeout_sec": {fmt.Sprint(int(g.waitFor.Seconds()))}}
		if etag != "" {
			q.Set("last_etag", etag)
		}
		limit = g.waitFor + 10*time.Second
	}
	value, newETag, err := g.metadata.get(ctx, preemptedPath, q, limit)
	return value == "TRUE", newETag, err
}

func (g *gceNotice) Preempted(ctx context.Context) (bool, error) {
	preempted, _, err := g.read(ctx, false, "")
	return preempted, err
}

func (g *gceNotice) Wait(ctx context.Context) error {
	var etag string
	wait, failing := false, false
	for {
		preempted, next, err := g.read(ctx, wait, etag)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if !failing {
				fmt.Fprintf(g.log, "wrapper: the Machine notice: read %s: %v (the wrapper asks again every %s)\n",
					g.metadata.base+preemptedPath, err, g.retry)
			}
			failing, wait, etag = true, false, ""
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(g.retry):
			}
			continue
		}
		if failing {
			fmt.Fprintln(g.log, "wrapper: the Machine notice answers again")
			failing = false
		}
		if preempted {
			return nil
		}
		wait, etag = true, next
	}
}

func newMachineNotice(cfg config, log io.Writer) (machineNotice, error) {
	switch cfg.machineNotice {
	case noticeGCE:
		return newGCENotice(cfg.metadataURL, log), nil
	case noticeNone:
		return noNotice{}, nil
	}
	return nil, errors.New("no Machine notice " + cfg.machineNotice)
}
