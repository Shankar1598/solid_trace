package main_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/chcol"
	"github.com/gofiber/fiber/v2"
	"github.com/solidtrace/event_store/pkg/clickhousetest"
)

func TestEventStoreStartsAgainstClickHouseAndIsHealthy(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()

	assertHealth(t, env, fiber.StatusOK, "ok")
}

func TestEventStoreStartsAgainOnTheClickHouseDatabaseItMade(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()

	env.Reopen(t)

	assertHealth(t, env, fiber.StatusOK, "ok")
}

func TestEventStoreIsUnhealthyWhileClickHouseIsUnreachable(t *testing.T) {
	link := newCuttableLink(t, clickhousetest.Config().Address)
	env := newTestEnv(t, func(env *TestEnv) { env.ClickHouseConfig.Address = link.Addr() })
	defer env.Cleanup()
	assertHealth(t, env, fiber.StatusOK, "ok")

	link.Cut()
	assertHealthOn(t, "ingest", env.App, fiber.StatusOK, "down")
	assertHealthOn(t, "query", env.QueryApp, fiber.StatusServiceUnavailable, "down")

	link.Restore()
	assertHealth(t, env, fiber.StatusOK, "ok")
}

func TestEventStoresConnectionReadsAttributesSortedAcrossSeveralParts(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()
	for i := range 4 {
		var logs []string
		for j := range 50 {
			at := testNow.Add(-time.Duration(i*50+j) * time.Second)
			attributes := map[string]any{"store_id": i*50 + j, "path": fmt.Sprintf("/p/%d", j), "cached": j%2 == 0}
			if j%3 == 0 {
				attributes["store_id"] = fmt.Sprintf("s%d", j)
			}
			attributes[fmt.Sprintf("only_in_%d", i)] = "x"
			logs = append(logs, logJSON(t, "m", at, attributes))
		}
		postAndProcess(t, env, logs...)
	}

	rows, err := env.ClickHouse.Conn().Query(context.Background(), "SELECT attributes FROM logs ORDER BY time")
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var attributes chcol.JSON
		if err := rows.Scan(&attributes); err != nil {
			t.Fatalf("Expected each Log's attributes read, got %v", err)
		}
		n++
	}
	if err := rows.Err(); err != nil || n != 200 {
		t.Errorf("Expected 200 Logs' attributes, got %d (%v)", n, err)
	}
}

func assertHealth(t *testing.T, env *TestEnv, status int, clickHouse string) {
	t.Helper()
	for name, app := range map[string]*fiber.App{"ingest": env.App, "query": env.QueryApp} {
		health := getHealth(t, name, app, status)
		got := health.Checks["clickhouse"]
		if got != "ok" && got != "" {
			got = "not ok"
		}
		if got != clickHouse {
			t.Errorf("%s /health has ClickHouse check %q, want %q (%v)", name, got, clickHouse, health.Checks)
		}
	}
}

func assertHealthOn(t *testing.T, name string, app *fiber.App, status int, clickHouse string) {
	t.Helper()
	if health := getHealth(t, name, app, status); health.ClickHouse != clickHouse {
		t.Errorf("%s /health has ClickHouse %q, want %q (%v)", name, health.ClickHouse, clickHouse, health.Checks)
	}
}

type healthBody struct {
	ClickHouse string            `json:"clickhouse"`
	Checks     map[string]string `json:"checks"`
}

func getHealth(t *testing.T, name string, app *fiber.App, status int) healthBody {
	t.Helper()
	req := httptest.NewRequest("GET", "/health", nil)
	resp, err := app.Test(req, 10000)
	if err != nil {
		t.Fatalf("%s /health: %v", name, err)
	}
	body, _ := io.ReadAll(resp.Body)
	var health healthBody
	if err := json.Unmarshal(body, &health); err != nil {
		t.Fatalf("%s /health: %v in %s", name, err, body)
	}
	if resp.StatusCode != status {
		t.Errorf("%s /health = %d, want %d (%s)", name, resp.StatusCode, status, body)
	}
	return health
}

type cuttableLink struct {
	listener net.Listener
	target   string

	mu    sync.Mutex
	cut   bool
	conns []net.Conn
}

func newCuttableLink(t *testing.T, target string) *cuttableLink {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	link := &cuttableLink{listener: listener, target: target}
	go link.accept()
	t.Cleanup(func() {
		listener.Close()
		link.Cut()
	})
	return link
}

func (l *cuttableLink) Addr() string { return l.listener.Addr().String() }

func (l *cuttableLink) Cut() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cut = true
	for _, conn := range l.conns {
		conn.Close()
	}
	l.conns = nil
}

func (l *cuttableLink) Restore() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cut = false
}

func (l *cuttableLink) accept() {
	for {
		client, err := l.listener.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			continue
		}
		go l.forward(client)
	}
}

func (l *cuttableLink) forward(client net.Conn) {
	server, err := net.Dial("tcp", l.target)
	if err != nil {
		client.Close()
		return
	}
	l.mu.Lock()
	if l.cut {
		l.mu.Unlock()
		client.Close()
		server.Close()
		return
	}
	l.conns = append(l.conns, client, server)
	l.mu.Unlock()
	go func() { io.Copy(server, client); server.Close() }()
	io.Copy(client, server)
	client.Close()
}
