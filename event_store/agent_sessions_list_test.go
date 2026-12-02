package main_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"
)

// The Agent sessions list and totals (spec, The agent ingest API: the
// read endpoints for Console): the Agent sessions of the Agent Project
// that the filters select, latest activity first, and the totals of the
// tokens and the estimated cost of those Agent sessions.

const (
	apiSession = "5a8c1e3f-7b2d-4e6a-9c0f-1d3b5e7a9c2e"
	oldSession = "9e1f3a5c-2b4d-4f6a-8c0e-3d5b7f9a1c4e"
)

type listedAgentSession struct {
	ID              string `json:"id"`
	First           string `json:"first"`
	Last            string `json:"last"`
	UserID          int64  `json:"user_id"`
	Harness         string `json:"harness"`
	Repository      string `json:"repository"`
	Folder          string `json:"folder"`
	RunID           string `json:"run_id"`
	Project         string `json:"project"`
	ParentSessionID string `json:"parent_session_id"`
	Model           string `json:"model"`
	Effort          string `json:"effort"`
	Title           string `json:"title"`
	CurrentStep     *struct {
		PersonMessage string `json:"person_message"`
		ToolCall      struct {
			Name string `json:"name"`
		} `json:"tool_call"`
		LastLineKind string `json:"last_line_kind"`
	} `json:"current_step"`
	TaskList        json.RawMessage `json:"task_list"`
	TaskListVersion uint32          `json:"task_list_version"`
	Input           uint64          `json:"input_tokens"`
	Output          uint64          `json:"output_tokens"`
	CacheRead       uint64          `json:"cache_read_tokens"`
	CacheWrite      uint64          `json:"cache_write_tokens"`
	CostUSD         *float64        `json:"cost_usd"`
	PersonMessages  uint64          `json:"person_messages"`
	Turns           uint64          `json:"turns"`
	ToolCalls       uint64          `json:"tool_calls"`
	Subagents       int             `json:"subagents"`
	Flags           []string        `json:"flags"`
}

type agentSessionsAnswer struct {
	AgentSessions []listedAgentSession `json:"agent_sessions"`
	Totals        struct {
		AgentSessions int      `json:"agent_sessions"`
		Input         uint64   `json:"input_tokens"`
		Output        uint64   `json:"output_tokens"`
		CacheRead     uint64   `json:"cache_read_tokens"`
		CacheWrite    uint64   `json:"cache_write_tokens"`
		CostUSD       *float64 `json:"cost_usd"`
		NoCost        int      `json:"no_cost"`
	} `json:"totals"`
	More         bool     `json:"more"`
	Repositories []string `json:"repositories"`
	Projects     []string `json:"projects"`
}

func listAgentSessions(t *testing.T, env *TestEnv, projectID int64, body map[string]any) agentSessionsAnswer {
	t.Helper()
	status, raw := postQueryApp(t, env, fmt.Sprintf("/api/%d/agent-sessions", projectID), body)
	if status != 200 {
		t.Fatalf("Expected 200 for %v, got %d: %s", body, status, raw)
	}
	var answer agentSessionsAnswer
	if err := json.Unmarshal(raw, &answer); err != nil {
		t.Fatalf("Decode %s: %v", raw, err)
	}
	return answer
}

func listedIDs(answer agentSessionsAnswer) []string {
	ids := []string{}
	for _, s := range answer.AgentSessions {
		ids = append(ids, s.ID)
	}
	return ids
}

// agentSessionsFixture is an Agent Project with four Agent sessions: two
// of one person in github.com/acme/shop (one of them in September), one
// of another person in github.com/acme/api, and a Run's in shop.
type agentSessionsFixture struct {
	agentOrganization
}

func newAgentSessionsFixture(t *testing.T, env *TestEnv) agentSessionsFixture {
	t.Helper()
	rows := newConsoleRows(t, env)
	o := agentOrganization{rows: rows, organization: rows.organization("Acme")}
	o.project = rows.agentProject(o.organization, "github.com/acme/shop", "github.com/acme/api")
	o.user, o.otherUser = rows.user(), rows.user()
	rows.member(o.organization, o.user)
	rows.member(o.organization, o.otherUser)
	write := []string{"sessions:write"}
	o.secret, _ = rows.apiToken(apiTokenRow{user: o.user, organization: o.organization, scopes: write})
	o.otherSecret, _ = rows.apiToken(apiTokenRow{user: o.otherUser, organization: o.organization, scopes: write})
	runSecret, _ := rows.apiToken(apiTokenRow{user: o.user, organization: o.organization, scopes: write, sessionIDs: []string{runSession}})

	env.Clock.Set(time.Date(2026, 9, 20, 12, 0, 0, 0, time.UTC))
	expectStatus(t, uploadUnit(t, env, o.secret, oldSession, unitUpload{path: "session.jsonl", body: jsonl(
		personAt("o1", "2026-09-20T10:00:00Z", "An old task"),
		replyAt("o2", "2026-09-20T10:00:05Z", "msg_o", "claude-opus-5-5", `{"type":"text","text":"Done."}`),
	)}), 200)
	env.ProcessAgentFiles(t)

	env.Clock.Set(time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC))
	expectStatus(t, uploadUnit(t, env, o.secret, laptopSession, unitUpload{path: "session.jsonl", body: jsonl(
		personAt("u1", "2026-10-02T11:00:00Z", "Add a cart page"),
		replyWithEffortAt("a1", "2026-10-02T11:00:05Z", "msg_1", "claude-opus-5-5", "high", `{"type":"tool_use","id":"toolu_1","name":"Read","input":{}}`),
		toolResultAt("u2", "2026-10-02T11:00:06Z", "toolu_1"),
	)}), 200)
	expectStatus(t, uploadUnit(t, env, o.otherSecret, apiSession, unitUpload{path: "session.jsonl", repository: "github.com/acme/api", body: jsonl(
		personAt("b1", "2026-10-03T09:00:00Z", "Fix the API"),
		replyAt("b2", "2026-10-03T09:00:05Z", "msg_2", "claude-sonnet-5-5", `{"type":"text","text":"Done."}`),
	)}), 200)
	expectStatus(t, uploadUnit(t, env, runSecret, runSession, unitUpload{path: "session.jsonl", runID: "run_42", project: "shop", body: jsonl(
		personAt("r1", "2026-10-03T10:00:00Z", "Fix issue 42"),
	)}), 200)
	env.ProcessAgentFiles(t)
	return agentSessionsFixture{o}
}

var octoberRange = map[string]any{"from": "2026-10-01T00:00:00Z", "to": "2026-10-04T00:00:00Z"}

func withFilters(filters map[string]any) map[string]any {
	return withRange(octoberRange, filters)
}

func withRange(timeRange, filters map[string]any) map[string]any {
	body := map[string]any{}
	for name, value := range timeRange {
		body[name] = value
	}
	for name, value := range filters {
		body[name] = value
	}
	return body
}

func TestTheAgentSessionsListGivesTheAgentSessionsOfTheRangeLatestFirstWithTheirTotals(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()
	f := newAgentSessionsFixture(t, env)

	answer := listAgentSessions(t, env, f.project, octoberRange)
	if got, want := listedIDs(answer), []string{runSession, apiSession, laptopSession}; !slices.Equal(got, want) {
		t.Fatalf("Expected the Agent sessions of October, latest activity first, %v, got %v", want, got)
	}
	cart := answer.AgentSessions[2]
	if cart.First != "2026-10-02T11:00:00Z" || cart.Last != "2026-10-02T11:00:06Z" || cart.UserID != f.user ||
		cart.Repository != "github.com/acme/shop" || cart.Model != "claude-opus-5-5" || cart.Effort != "high" || cart.Harness != "claude-code" ||
		cart.Input != 10 || cart.Output != 50 || cart.CacheRead != 1000 || cart.CacheWrite != 100 ||
		cart.PersonMessages != 1 || cart.ToolCalls != 1 || cart.CostUSD == nil || math.Abs(*cart.CostUSD-0.00174) > 1e-12 {
		t.Errorf("Unexpected row of the cart Agent session %+v", cart)
	}
	if s := cart.CurrentStep; s == nil || s.PersonMessage != "Add a cart page" || s.ToolCall.Name != "Read" || s.LastLineKind != "user/tool_result" {
		t.Errorf("Unexpected current step of the cart Agent session %+v", s)
	}
	run := answer.AgentSessions[0]
	if run.RunID != "run_42" || run.Project != "shop" || run.CostUSD != nil || run.Flags == nil {
		t.Errorf("Expected the Run's row with no cost and a list of flags, got %+v", run)
	}

	totals := answer.Totals
	if totals.AgentSessions != 3 || totals.Input != 20 || totals.Output != 100 || totals.CacheRead != 2000 ||
		totals.CacheWrite != 200 || totals.NoCost != 1 || answer.More {
		t.Errorf("Expected the totals of the three Agent sessions, one with no cost, got %+v", answer)
	}
	if totals.CostUSD == nil || math.Abs(*totals.CostUSD-(0.00174+0.00087)) > 1e-12 {
		t.Errorf("Expected the sum of the two costs, got %v", totals.CostUSD)
	}
	if want := []string{"github.com/acme/api", "github.com/acme/shop"}; !slices.Equal(answer.Repositories, want) {
		t.Errorf("Expected the repositories of the range %v, got %v", want, answer.Repositories)
	}
	// The Projects of the range's Runs: an engineer's own Agent session has none.
	if want := []string{"shop"}; !slices.Equal(answer.Projects, want) {
		t.Errorf("Expected the Projects of the range's Runs %v, got %v", want, answer.Projects)
	}

	september := listAgentSessions(t, env, f.project, map[string]any{"from": "2026-09-19T00:00:00Z", "to": "2026-09-21T00:00:00Z"})
	if got := listedIDs(september); !slices.Equal(got, []string{oldSession}) {
		t.Errorf("Expected only the September Agent session, got %v", got)
	}
	// An Agent session is in a range when it has activity in it.
	hour := listAgentSessions(t, env, f.project, map[string]any{"from": "2026-10-03T09:30:00Z", "to": "2026-10-03T10:30:00Z"})
	if got := listedIDs(hour); !slices.Equal(got, []string{runSession}) {
		t.Errorf("Expected only the Run's Agent session at 10:00, got %v", got)
	}
}

func TestTheAgentSessionsFiltersSelectThePersonTheRepositoryTheProjectAndTheRun(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()
	f := newAgentSessionsFixture(t, env)

	for _, c := range []struct {
		name    string
		filters map[string]any
		want    []string
	}{
		{"a person", map[string]any{"user_id": f.user}, []string{runSession, laptopSession}},
		{"another person", map[string]any{"user_id": f.otherUser}, []string{apiSession}},
		{"a repository", map[string]any{"repository": "github.com/acme/api"}, []string{apiSession}},
		// The Project (Runs) filter selects the Agent sessions of Runs only.
		{"a Project of Runs", map[string]any{"project": "shop"}, []string{runSession}},
		{"another Project", map[string]any{"project": "blog"}, []string{}},
		{"the Agent sessions of Runs", map[string]any{"run": "run"}, []string{runSession}},
		{"the Agent sessions of no Run", map[string]any{"run": "none"}, []string{apiSession, laptopSession}},
		{"a person and a repository", map[string]any{"user_id": f.user, "repository": "github.com/acme/api"}, []string{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			answer := listAgentSessions(t, env, f.project, withFilters(c.filters))
			if got := listedIDs(answer); !slices.Equal(got, c.want) {
				t.Errorf("Expected %v, got %v", c.want, got)
			}
			if answer.Totals.AgentSessions != len(c.want) {
				t.Errorf("Expected the totals of the %d rows, got %+v", len(c.want), answer.Totals)
			}
		})
	}

	t.Run("the totals of the person's rows", func(t *testing.T) {
		totals := listAgentSessions(t, env, f.project, withFilters(map[string]any{"user_id": f.otherUser})).Totals
		if totals.Input != 10 || totals.CostUSD == nil || math.Abs(*totals.CostUSD-0.00087) > 1e-12 || totals.NoCost != 0 {
			t.Errorf("Expected the tokens and the cost of the api Agent session, got %+v", totals)
		}
	})

	t.Run("no cost is not a cost of 0", func(t *testing.T) {
		totals := listAgentSessions(t, env, f.project, withFilters(map[string]any{"run": "run"})).Totals
		if totals.CostUSD != nil || totals.NoCost != 1 {
			t.Errorf("Expected no cost total, got %+v", totals)
		}
	})

	t.Run("a limit gives the latest rows and the totals of all", func(t *testing.T) {
		answer := listAgentSessions(t, env, f.project, withFilters(map[string]any{"limit": 1}))
		if got := listedIDs(answer); !slices.Equal(got, []string{runSession}) || !answer.More || answer.Totals.AgentSessions != 3 {
			t.Errorf("Expected the latest row, more, and the totals of the three, got %v %+v", got, answer)
		}
	})

	t.Run("a limit of all the rows gives no more", func(t *testing.T) {
		answer := listAgentSessions(t, env, f.project, withFilters(map[string]any{"limit": 3}))
		if got := listedIDs(answer); len(got) != 3 || answer.More {
			t.Errorf("Expected the three rows and no more, got %v %+v", got, answer)
		}
		answer = listAgentSessions(t, env, f.project, withFilters(map[string]any{"limit": 2}))
		if got := listedIDs(answer); len(got) != 2 || !answer.More {
			t.Errorf("Expected two rows and more, got %v %+v", got, answer)
		}
	})

	t.Run("another Project has none of them", func(t *testing.T) {
		if got := listedIDs(listAgentSessions(t, env, f.project+1000, octoberRange)); len(got) != 0 {
			t.Errorf("Expected no Agent sessions, got %v", got)
		}
	})
}

func TestAlsoRunsAddsTheAgentSessionsOfRunsWithAnyActivityTime(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()
	f := newAgentSessionsFixture(t, env)
	const idleSession, otherSession = "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d", "1b2c3d4e-5f6a-4b7c-9d8e-0f1a2b3c4d5e"
	runSecret, _ := f.rows.apiToken(apiTokenRow{user: f.user, organization: f.organization, scopes: []string{"sessions:write"},
		sessionIDs: []string{idleSession, otherSession}})
	env.Clock.Set(time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC))
	for session, run := range map[string]string{idleSession: "run_idle", otherSession: "run_other"} {
		expectStatus(t, uploadUnit(t, env, runSecret, session, unitUpload{path: "session.jsonl", runID: run, project: "shop", body: jsonl(
			personAt("i1", "2026-09-10T10:00:00Z", "Wait for a person"),
		)}), 200)
	}
	env.ProcessAgentFiles(t)

	for _, c := range []struct {
		name    string
		filters map[string]any
		want    []string
	}{
		{"no Run", map[string]any{}, []string{runSession, apiSession, laptopSession}},
		{"a Run with old activity, and not another one", map[string]any{"also_runs": []string{"run_idle"}},
			[]string{runSession, apiSession, laptopSession, idleSession}},
		{"a Run with activity in the range, one time", map[string]any{"also_runs": []string{"run_42", "run_idle"}},
			[]string{runSession, apiSession, laptopSession, idleSession}},
		{"a filter selects from these too", map[string]any{"also_runs": []string{"run_idle"}, "project": "blog"}, []string{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			answer := listAgentSessions(t, env, f.project, withFilters(c.filters))
			if got := listedIDs(answer); !slices.Equal(got, c.want) || answer.Totals.AgentSessions != len(c.want) {
				t.Errorf("Expected %v and their totals, got %v %+v", c.want, got, answer.Totals)
			}
		})
	}
}

// wideSession is an Agent session that starts before the others of the
// fixture and has the latest activity, with the most tokens and a model
// with no price, so no cost.
const wideSession = "c3d4e5f6-1a2b-4c3d-8e4f-5a6b7c8d9e0f"

func TestTheAgentSessionsListSortsByEachColumnInBothDirections(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()
	f := newAgentSessionsFixture(t, env)
	expectStatus(t, uploadUnit(t, env, f.secret, wideSession, unitUpload{path: "session.jsonl", body: jsonl(
		personAt("w1", "2026-10-01T08:00:00Z", "A long task"),
		replyAt("w2", "2026-10-01T08:00:05Z", "msg_w1", "claude-unknown-1", `{"type":"text","text":"Started."}`),
		replyAt("w3", "2026-10-03T11:00:00Z", "msg_w2", "claude-unknown-1", `{"type":"text","text":"Done."}`),
	)}), 200)
	env.ProcessAgentFiles(t)

	// The laptop and the api Agent sessions have the same tokens, so they
	// go by id; the Run's and the wide one have no cost, so they come after
	// those with a cost, in both directions, by id.
	for _, c := range []struct {
		sort, direction string
		want            []string
	}{
		{"", "", []string{wideSession, runSession, apiSession, laptopSession}},
		{"last", "desc", []string{wideSession, runSession, apiSession, laptopSession}},
		{"last", "asc", []string{laptopSession, apiSession, runSession, wideSession}},
		{"start", "desc", []string{runSession, apiSession, laptopSession, wideSession}},
		{"start", "asc", []string{wideSession, laptopSession, apiSession, runSession}},
		{"tokens", "", []string{wideSession, laptopSession, apiSession, runSession}},
		{"tokens", "asc", []string{runSession, laptopSession, apiSession, wideSession}},
		{"cost", "desc", []string{laptopSession, apiSession, runSession, wideSession}},
		{"cost", "asc", []string{apiSession, laptopSession, runSession, wideSession}},
	} {
		t.Run(c.sort+" "+c.direction, func(t *testing.T) {
			body := withFilters(map[string]any{})
			if c.sort != "" {
				body["sort"] = c.sort
			}
			if c.direction != "" {
				body["direction"] = c.direction
			}
			answer := listAgentSessions(t, env, f.project, body)
			if got := listedIDs(answer); !slices.Equal(got, c.want) {
				t.Errorf("Expected %v, got %v", c.want, got)
			}
			if answer.Totals.AgentSessions != 4 || answer.Totals.NoCost != 2 {
				t.Errorf("Expected the totals of the four Agent sessions in each order, got %+v", answer.Totals)
			}
		})
	}

	// The limit takes the first rows of the order, not those of the latest
	// activity; the totals are still of all.
	t.Run("a limit after the sort", func(t *testing.T) {
		answer := listAgentSessions(t, env, f.project, withFilters(map[string]any{"sort": "cost", "direction": "asc", "limit": 2}))
		if got := listedIDs(answer); !slices.Equal(got, []string{apiSession, laptopSession}) || !answer.More || answer.Totals.AgentSessions != 4 {
			t.Errorf("Expected the two cheapest rows, more, and the totals of the four, got %v %+v", got, answer)
		}
		answer = listAgentSessions(t, env, f.project, withFilters(map[string]any{"sort": "start", "direction": "asc", "limit": 1}))
		if got := listedIDs(answer); !slices.Equal(got, []string{wideSession}) || !answer.More {
			t.Errorf("Expected the earliest start only, and more, got %v %+v", got, answer)
		}
	})
}

// The 2-second rule (spec, Storage): if a sessions-page query takes more
// than 2 seconds, an agent_messages table is necessary. The fixture is a
// month of ten engineers, each with 12 Agent sessions a day of a main
// transcript, two subagents and 40 versions of its Agent tasks. It is written as rows of agent_sessions,
// as the parse writes them, so that it is fast to make.
func TestTheAgentSessionsListOfAMonthOfTenEngineersAnswersInLessThanTwoSeconds(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()
	const (
		engineers = 10
		sessions  = engineers * 12 * 30
		projectID = 123
	)
	start := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	err := env.ClickHouse.Conn().Exec(context.Background(), `INSERT INTO agent_sessions
		SELECT ? AS project_id, toDate(at) AS day, reinterpretAsUUID(MD5(toString(s))) AS session_id,
			if(n % 3 = 0, 'session.jsonl', concat('subagents/agent-', toString(n % 3), '.jsonl')) AS path, 1 AS version,
			at AS first_time, at + toIntervalMinute(40) AS last_time, s % ? + 1 AS user_id, 'claude-code' AS harness,
			concat('github.com/acme/repository-', toString(s % 5)) AS repository, '' AS folder,
			if(s % 7 = 0, concat('run_', toString(s)), '') AS run_id, if(s % 7 = 0, 'shop', '') AS factory_project,
			'' AS parent_session_id, 2000 AS input_tokens, 30000 AS output_tokens, 4000000 AS cache_read_tokens,
			200000 AS cache_write_tokens, 3.5 AS price_cost_usd, 80 AS replies, 0 AS unpriced_replies,
			tuple(toUInt64(900000), 'claude-opus-5-5') AS last_reply, tuple(toUInt64(0), toFloat64(0)) AS last_cost_state,
			if(n % 3 = 0, 12, 0) AS person_messages, if(n % 3 = 0, 10, 0) AS turns, 150 AS tool_calls,
			1 AS has_start, 0 AS flags,
			if(n % 3 = 0, tuple(toUInt8(1), toUInt64(800000), concat('Session ', toString(s))), tuple(toUInt8(0), toUInt64(0), '')) AS title,
			tuple(toUInt64(900000), 'high') AS last_reply_effort,
			tuple(toUInt64(800000), repeat('p', 200)) AS last_person_message, tuple(toUInt64(900000), repeat('a', 200)) AS last_agent_text,
			tuple(toUInt64(900000), 'Bash', repeat('d', 200)) AS last_tool_call, tuple(toUInt64(900000), 'assistant/tool_use') AS last_line_kind,
			'' AS task_list
		FROM (SELECT number AS n, intDiv(number, 3) AS s,
			toDateTime64(?, 6, 'UTC') + toIntervalSecond(intDiv(intDiv(number, 3) * 2592000, ?)) AS at
			FROM numbers(?))`, projectID, engineers, start, sessions, sessions*3)
	if err != nil {
		t.Fatalf("Insert the month of Agent sessions: %v", err)
	}
	// Each Agent session also has 40 versions of its tasks.json.
	err = env.ClickHouse.Conn().Exec(context.Background(), `INSERT INTO agent_sessions
		(project_id, day, session_id, path, version, first_time, last_time, user_id, harness, repository, run_id, factory_project, has_start, task_list)
		SELECT ?, toDate(at), id, concat(toString(id), '/solidtrace/tasks.json'), n % 40 + 1, at, at + toIntervalMinute(40),
			s % ? + 1, 'claude-code', concat('github.com/acme/repository-', toString(s % 5)),
			if(s % 7 = 0, concat('run_', toString(s)), ''), if(s % 7 = 0, 'shop', ''), 1, concat('"', toString(n), repeat('t', 600), '"')
		FROM (SELECT number AS n, intDiv(number, 40) AS s, reinterpretAsUUID(MD5(toString(s))) AS id,
			toDateTime64(?, 6, 'UTC') + toIntervalSecond(intDiv(s * 2592000, ?)) AS at
			FROM numbers(?))`, projectID, engineers, start, sessions, sessions*40)
	if err != nil {
		t.Fatalf("Insert the versions of the lists of Agent tasks: %v", err)
	}

	month := map[string]any{"from": start.Format(time.RFC3339), "to": start.AddDate(0, 0, 30).Format(time.RFC3339)}
	for _, c := range []struct {
		name string
		body map[string]any
		want int
	}{
		{"the whole month", month, sessions},
		{"one engineer", withRange(month, map[string]any{"user_id": 3}), sessions / engineers},
		{"one repository of no Run", withRange(month, map[string]any{"repository": "github.com/acme/repository-2", "run": "none"}), 0},
	} {
		began := time.Now()
		answer := listAgentSessions(t, env, projectID, c.body)
		took := time.Since(began)
		if c.want != 0 && answer.Totals.AgentSessions != c.want {
			t.Errorf("%s: expected %d Agent sessions, got %d", c.name, c.want, answer.Totals.AgentSessions)
		}
		if took > 2*time.Second {
			t.Errorf("%s: expected an answer in less than 2 seconds, it took %s", c.name, took)
		}
		t.Logf("%s: %d Agent sessions in %s", c.name, answer.Totals.AgentSessions, took)
	}
}

func TestTheAgentSessionsListRefusesABadRequest(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()
	tooManyRuns := make([]string, 501)
	for i := range tooManyRuns {
		tooManyRuns[i] = fmt.Sprintf("run_%d", i)
	}

	for _, body := range []map[string]any{
		{},
		{"from": "2026-10-04T00:00:00Z", "to": "2026-10-01T00:00:00Z"},
		withFilters(map[string]any{"run": "maybe"}),
		withFilters(map[string]any{"also_runs": tooManyRuns}),
		withFilters(map[string]any{"limit": -1}),
		withFilters(map[string]any{"limit": 501}),
		withFilters(map[string]any{"sort": "title"}),
		withFilters(map[string]any{"sort": "Tokens"}),
		withFilters(map[string]any{"direction": "up"}),
		withFilters(map[string]any{"sort": "tokens", "direction": "descending"}),
	} {
		if status, raw := postQueryApp(t, env, "/api/123/agent-sessions", body); status != 400 {
			t.Errorf("Expected 400 for %v, got %d: %s", body, status, raw)
		}
	}
}

// A line's time can be up to one hour after the time when the server
// stored it. An Agent session stored just before midnight, with its lines
// just after midnight, has its row on the day before them: a range that
// starts after midnight must still list it.
func TestTheAgentSessionsListGivesAnAgentSessionStoredOnTheDayBeforeItsLines(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()
	o := newAgentOrganization(t, env)

	env.Clock.Set(time.Date(2026, 10, 2, 23, 30, 0, 0, time.UTC))
	expectStatus(t, uploadUnit(t, env, o.secret, laptopSession, unitUpload{path: "session.jsonl", body: jsonl(
		personAt("u1", "2026-10-03T00:20:00Z", "Add a cart page"),
		replyAt("a1", "2026-10-03T00:20:05Z", "msg_1", "claude-opus-5-5", `{"type":"text","text":"Done."}`),
	)}), 200)
	env.ProcessAgentFiles(t)

	answer := listAgentSessions(t, env, o.project, map[string]any{"from": "2026-10-03T00:10:00Z", "to": "2026-10-03T01:00:00Z"})
	if got := listedIDs(answer); !slices.Equal(got, []string{laptopSession}) {
		t.Errorf("Expected the Agent session stored on the day before its lines, got %v", got)
	}
}

// An old Agent session that uploads late, with a side file as a tool
// result: the side file has no lines, so only its stored time is known. The
// Agent session's times and its place in a range are the times of its
// lines, never the upload time.
func TestAnOldAgentSessionUploadedLateKeepsItsOwnTimesWithASideFile(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()
	o := newAgentOrganization(t, env)

	env.Clock.Set(time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC))
	expectStatus(t, uploadUnit(t, env, o.secret, laptopSession, unitUpload{path: "session.jsonl", body: jsonl(
		personAt("u1", "2026-10-02T11:00:00Z", "Add a cart page"),
		replyAt("a1", "2026-10-02T11:00:05Z", "msg_1", "claude-opus-5-5", `{"type":"text","text":"Done."}`),
	)}), 200)
	expectStatus(t, uploadUnit(t, env, o.secret, laptopSession, unitUpload{path: "tool-results/toolu_01.txt",
		contentHash: "sha256:aa", body: []byte("the output")}), 200)
	env.ProcessAgentFiles(t)

	october := listAgentSessions(t, env, o.project, map[string]any{"from": "2026-10-01T00:00:00Z", "to": "2026-10-04T00:00:00Z"})
	if len(october.AgentSessions) != 1 || october.AgentSessions[0].Last != "2026-10-02T11:00:05Z" ||
		october.AgentSessions[0].First != "2026-10-02T11:00:00Z" {
		t.Errorf("Expected the times of the lines, got %+v", october.AgentSessions)
	}
	upload := listAgentSessions(t, env, o.project, map[string]any{"from": "2026-10-19T00:00:00Z", "to": "2026-10-21T00:00:00Z"})
	if got := listedIDs(upload); len(got) != 0 {
		t.Errorf("Expected no Agent session in the range of the upload day, got %v", got)
	}
}

// untimedLines are lines that Claude Code writes with no timestamp: at the
// start of a transcript, before each turn and at the end.
var untimedLines = []string{
	`{"type":"mode","mode":"default","sessionId":"x"}`,
	`{"type":"permission-mode","permissionMode":"default","sessionId":"x"}`,
	`{"type":"last-prompt","lastPrompt":"Add a cart page","sessionId":"x"}`,
	`{"type":"ai-title","aiTitle":"Cart page","sessionId":"x"}`,
}

// An old Agent session uploaded again, as after its Agent Project was
// deleted: its units start with lines that have no timestamp, and a later
// unit has only such lines. Those lines are not activity, so the Agent
// session keeps the times of its timed lines and is not in the range of the
// upload. An Agent session with no timed line is in no range, and its times
// are the time when the server stored it.
func TestTheAgentSessionsListTakesNoActivityFromLinesWithNoTimestamp(t *testing.T) {
	env := setupTestEnv(t)
	defer env.Cleanup()
	o := newAgentOrganization(t, env)

	upload := time.Date(2026, 10, 20, 12, 2, 54, 355220000, time.UTC)
	env.Clock.Set(upload)
	first := jsonl(append(append(append([]string{}, untimedLines...),
		personAt("u1", "2026-10-02T11:00:00Z", "Add a cart page"),
		replyAt("a1", "2026-10-02T11:00:05Z", "msg_1", "claude-opus-5-5", `{"type":"text","text":"Done."}`)),
		untimedLines...)...)
	expectStatus(t, uploadUnit(t, env, o.secret, laptopSession, unitUpload{path: "session.jsonl", body: first}), 200)
	expectStatus(t, uploadUnit(t, env, o.secret, apiSession, unitUpload{path: "session.jsonl", body: jsonl(untimedLines...)}), 200)
	env.ProcessAgentFiles(t)
	env.Clock.Set(upload.Add(time.Hour))
	expectStatus(t, uploadUnit(t, env, o.secret, laptopSession, unitUpload{path: "session.jsonl", offset: len(first),
		body: jsonl(untimedLines...)}), 200)
	env.ProcessAgentFiles(t)

	if got := listedIDs(listAgentSessions(t, env, o.project, map[string]any{
		"from": "2026-10-20T00:00:00Z", "to": "2026-10-21T00:00:00Z",
	})); len(got) != 0 {
		t.Errorf("Expected no Agent session with activity on the day of the upload, got %v", got)
	}
	october := listAgentSessions(t, env, o.project, octoberRange)
	if len(october.AgentSessions) != 1 || october.AgentSessions[0].ID != laptopSession ||
		october.AgentSessions[0].First != "2026-10-02T11:00:00Z" || october.AgentSessions[0].Last != "2026-10-02T11:00:05Z" {
		t.Errorf("Expected the old Agent session with the times of its timed lines, got %+v", october.AgentSessions)
	}
	if got := october.AgentSessions[0].Title; got != "Cart page" {
		t.Errorf("Expected the untimed ai-title to give the title, got %q", got)
	}
	untimed := sessionTotalsOf(t, env, o.project, apiSession)
	if !untimed.First.Equal(upload) || !untimed.Last.Equal(upload) {
		t.Errorf("Expected the stored time %s as the first and last time of an Agent session with no timed line, got %s and %s",
			upload, untimed.First, untimed.Last)
	}
}
