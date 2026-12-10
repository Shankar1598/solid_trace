package handler_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/solidtrace/event_store/handler"
)

type fails struct{ err error }

func (f fails) Ping() error { return f.err }

func TestHealthSaysWhichPartIsUp(t *testing.T) {
	lastTry := errors.New("dial tcp 127.0.0.1:4200: connection refused")
	for _, tc := range []struct {
		name                    string
		pebble, clickHouse      handler.Pinger
		ingestCode, queryCode   int
		ingest, clickHouseIs    string
		ingestCheck, queryCheck string
	}{
		{"both up", answers{}, answers{}, 200, 200, "up", "ready", "ok", "ok"},
		{"ClickHouse starts", answers{}, fails{handler.ErrClickHouseStarting}, 200, 503, "up", "starting", "starting", "ClickHouse is starting"},
		{"a step of the start fails", answers{}, fails{fmt.Errorf("%w. The last try failed: %w", handler.ErrClickHouseStarting, lastTry)},
			200, 503, "up", "starting", "starting", lastTry.Error()},
		{"ClickHouse fails after the start passed", answers{}, fails{lastTry}, 200, 503, "up", "down", "unreachable", lastTry.Error()},
		{"Pebble fails", fails{errors.New("pebble: disk full")}, answers{}, 503, 503, "down", "ready", "ok", "ok"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			health := handler.NewHealthHandler(tc.pebble, tc.clickHouse)
			ingestApp := fiber.New()
			handler.RegisterIngestRoutes(ingestApp, nil, health)
			queryApp := fiber.New()
			queryApp.Get("/health", health.Health)

			for _, port := range []struct {
				name  string
				app   *fiber.App
				code  int
				check string
			}{{"ingest", ingestApp, tc.ingestCode, tc.ingestCheck}, {"query", queryApp, tc.queryCode, tc.queryCheck}} {
				req := httptest.NewRequest("GET", "/health", nil)
				resp, err := port.app.Test(req)
				if err != nil {
					t.Fatalf("%s /health: %v", port.name, err)
				}
				body, _ := io.ReadAll(resp.Body)
				var got struct {
					Status, Ingest, ClickHouse string
					Checks                     map[string]string
				}
				if err := json.Unmarshal(body, &got); err != nil {
					t.Fatalf("%s /health: %v in %s", port.name, err, body)
				}
				wantStatus := "unhealthy"
				if tc.ingest == "up" && tc.clickHouseIs == "ready" {
					wantStatus = "healthy"
				}
				if resp.StatusCode != port.code || got.Status != wantStatus || got.Ingest != tc.ingest ||
					got.ClickHouse != tc.clickHouseIs || !matchesCheck(port.name, got.Checks["clickhouse"], port.check) {
					t.Errorf("%s /health = %d %s, want %d with status %q, ingest %q, ClickHouse %q and a ClickHouse check that has %q",
						port.name, resp.StatusCode, body, port.code, wantStatus, tc.ingest, tc.clickHouseIs, port.check)
				}
			}
		})
	}
}

func matchesCheck(port, got, want string) bool {
	if port == "ingest" {
		return got == want
	}
	return strings.Contains(got, want)
}

func TestIngestHealthHasNoErrorTextOfAFailedStartStep(t *testing.T) {
	lastTry := errors.New("dial tcp 10.100.0.3:4200: connection refused; config_dir /storage/clickhouse/conf.d")
	health := handler.NewHealthHandler(
		fails{errors.New("open /storage/pebble/production/events: disk full")},
		fails{fmt.Errorf("%w. The last try to prepare failed: %w", handler.ErrClickHouseStarting, lastTry)})
	ingestApp := fiber.New()
	handler.RegisterIngestRoutes(ingestApp, nil, health)
	queryApp := fiber.New()
	queryApp.Get("/health", health.Health)

	for _, tc := range []struct {
		name  string
		app   *fiber.App
		leaks bool
	}{{"ingest", ingestApp, false}, {"query", queryApp, true}} {
		req := httptest.NewRequest("GET", "/health", nil)
		resp, err := tc.app.Test(req)
		if err != nil {
			t.Fatalf("%s /health: %v", tc.name, err)
		}
		body, _ := io.ReadAll(resp.Body)
		for _, detail := range []string{"10.100.0.3", "/storage/clickhouse/conf.d", "/storage/pebble", "disk full"} {
			if has := strings.Contains(string(body), detail); has != tc.leaks {
				t.Errorf("%s /health has %q = %v, want %v: %s", tc.name, detail, has, tc.leaks, body)
			}
		}
	}
}
