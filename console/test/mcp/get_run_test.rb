# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class McpGetRunTest < ActiveSupport::TestCase
  include McpTestHelper
  include RunDetailsHelper

  DISPATCHER = "http://10.100.0.3:8080"

  setup do
    @user = create(:user)
    @acme = create(:organization, slug: "acme", dispatcher_url: DISPATCHER)
    create(:organization_user, organization: @acme, user: @user, role: :member)
    @agent = create(:project, organization: @acme, name: "Agent sessions", slug: "agent-sessions", agent: true)
    travel_to Time.utc(2026, 12, 22, 12, 0, 0)
    stub_event_store_runs
    stub_agent_sessions
  end

  def stub_agent_sessions(url_project = @agent)
    stub_request(:post, "#{EventStore.base_url}/api/#{url_project.id}/agent-sessions/by-id")
      .to_return(status: 200, headers: JSON_TYPE, body: { agent_sessions: [] }.to_json)
  end

  def get_run(run)
    stub_run_read(DISPATCHER, run)
    got = call_tool(:get_run, user: @user, run: run["id"])
    assert_not got.error?, got.text
    got
  end

  def get_run_error(id)
    got = call_tool(:get_run, user: @user, run: id)
    assert got.error?, got.text
    got.text
  end

  test "get_run gives each field of the Run from one read of the Dispatcher, and asks EventStore for no Run" do
    run = shared_run("task")

    got = get_run(run)

    fields = got.json["run"]
    assert_equal [ run["id"], "taken_over", "taken over by Ben", "task", "shop", "bitbucket.org/example/shop", "web", "main", "person", "Fix the cart total" ],
      fields.values_at("id", "state", "reason", "run_kind", "project", "repository", "folder", "base_branch", "trigger", "title")
    assert_equal [ { "kind" => "person", "id" => "7", "name" => "Ana" }, { "url" => "", "outcome" => "" }, 4, true, false ],
      fields.values_at("actor", "pr", "executions", "active", "closed")
    assert_equal [ "opus", "high", "2026-12-22T09:51:00.123Z", false ], fields.values_at("model", "effort", "last_event_at", "last_event_estimated")
    assert_equal 0, got.json["events_missing"]
    assert_equal [ "prices.md" ], got.json["memory"].pluck("name")
    assert_equal %w[T1 T2], got.json.dig("board", "tickets").pluck("id")
    assert_equal "http://console.test/acme/runs/#{run["id"]}", got.link
    assert_run_reads DISPATCHER, run["id"], [ { "detail" => "1" } ], user: @user, organization: @acme
    assert_no_run_read_from_event_store
  end

  test "get_run gives each row of the PR gate with what is missing, its repair, and if the gate refused the call" do
    row = get_run(shared_run("task")).json.dig("board", "would_refuse").sole

    assert_equal [ [ { "item" => "open_tickets", "text" => "Build tickets are not done or dropped: T2 (build)",
                       "repair" => "end or drop each one with solidtrace ticket ID EVENT" } ], true, true ],
      row.values_at("missing", "refuses", "refused")
  end

  test "get_run gives each Execution with its end, its reason and who started it, also of a lost machine and of a take-over" do
    first, lost, _, live = get_run(shared_run("task")).json["executions"]

    assert_equal [ "x1", "2026-12-22T09:01:00.000Z", "2026-12-22T09:11:00.000Z", 600, "reported", 0, "team-1", "agent-1", "headless", nil ],
      first.values_at("id", "started_at", "ended_at", "duration_seconds", "reason", "exit_code", "account", "vm", "form", "attach")
    assert_equal({ "kind" => "person", "id" => "7", "name" => "Ana" }, first["actor"])
    assert_equal [ "2026-12-22T09:25:00.000Z", 240, "the machine was lost", nil ], lost.values_at("ended_at", "duration_seconds", "reason", "exit_code")
    assert_equal [ "x4", nil, nil, "interactive", "ssh agent-4 -t sudo -u agent hc attach take-over", "ssh agent-4 -t sudo -n -iu agent",
                   "ssh agent-4 -t sudo -n -i", "ssh agent-4 -T sudo -n -u agent -H hc connect #" ],
      live.values_at("id", "ended_at", "duration_seconds", "form", "attach", "shell", "root_shell", "herdr_via")
    assert_equal({ "kind" => "person", "id" => "8", "name" => "Ben" }, live["actor"])
  end

  test "get_run gives the person, the VM and the attach command of a second take-over" do
    run = shared_run("task")
    ben = run["executions"].last
    attach = "ssh agent-5 -t sudo -u agent hc attach take-over"
    ana = ben.merge("id" => "x5", "started_at" => "2026-12-22T09:58:00Z", "vm" => "agent-5", "attach" => attach,
      "taken_over_by" => { "kind" => "person", "id" => "7", "name" => "Ana" })
    ben.merge!("state" => "ended", "ended_at" => "2026-12-22T09:55:00Z", "end_reason" => "handed back")
    run["executions"] << ana

    first, second = get_run(run).json["executions"].last(2)

    assert_equal [ "x4", "Ben", "agent-4", "2026-12-22T09:55:00.000Z" ], [ first["id"], first.dig("actor", "name"), first["vm"], first["ended_at"] ]
    assert_equal [ "x5", "Ana", "agent-5", attach, nil ], [ second["id"], second.dig("actor", "name"), *second.values_at("vm", "attach", "ended_at") ]
  end

  test "get_run gives no attach commands for a stopped dev environment whose Execution still runs" do
    run = shared_run("environment")
    run["state"] = run["detail"]["row"]["state"] = "stopped"

    got = get_run(run).json

    assert_equal [ "stopped", nil ], [ got.dig("run", "state"), got.dig("executions", 0, "ended_at") ], "the Execution still runs"
    assert_equal [ nil, nil, nil, nil ], got.values_at("attach", "shell", "root_shell", "herdr_via")
    assert_not got["ready"]
  end

  test "get_run gives the lost machine as the reason of an Execution with no other reason" do
    run = shared_run("task")
    run["executions"][1].delete("end_reason")

    assert_equal "machine lost", get_run(run).json["executions"][1]["reason"]
  end

  test "get_run gives the last report with its time, and the time and the output of each check" do
    report = get_run(shared_run("task")).json["report"]

    assert_equal [ "2026-12-22T09:45:00.000Z", "x3", "done", "The newest price rule wins now.", [ "artifacts/cart.png", "artifacts/report.md" ] ],
      report.values_at("time", "execution_id", "outcome", "summary", "artifacts")
    assert_nil report["question"], "the question is of the report before it"
    assert_equal [ [ "go test ./...", "pass", 0, "ok  \tshop/cart\t0.412s\n" ], [ "bin/lint", "fail", 2, "cart.go:12: unused variable\n" ] ],
      report["checks"].map { |check| check.values_at("command", "result", "exit_status", "output_tail") }
    assert_equal [ Time.utc(2026, 12, 22, 9, 41), Time.utc(2026, 12, 22, 9, 42) ], report["checks"].map { |check| Time.iso8601(check["time"]) }
  end

  test "get_run gives each run event in order, with its actor and its own details" do
    run = shared_run("task")

    events = get_run(run).json["events"]

    assert_equal run["detail"]["events"].map { |e| e.values_at("run.seq", "event.kind", "run.state", "message") },
      events.map { |e| e.values_at("seq", "kind", "state", "message") }
    message = events[3]
    assert_equal [ "2026-12-22T09:05:00.000Z", { "kind" => "person", "id" => "9", "name" => "Cy" } ], message.values_at("time", "actor")
    assert_equal({ "message.id" => "m1", "message.text" => "Also fix the tax line" }, message["details"].except("run.flags"))
    assert_equal [ "x1", "needs_a_person" ], [ events[4]["execution_id"], events[4].dig("details", "report.outcome") ]
  end

  test "get_run gives the Agent tasks of each Agent session of the Run, in order" do
    run = shared_run("task")

    got = get_run(run)

    assert_equal [], got.json["task_lists"]
    assert_requested :post, "#{EventStore.base_url}/api/#{@agent.id}/agent-sessions/by-id",
      body: { session_ids: run["detail"]["sessions"] }.to_json, times: 1
  end

  test "get_run gives a dev environment its commands, its start steps from its Executions, and its data disk" do
    run = shared_run("environment")
    vm = "env-#{run["id"]}"
    lost = { "id" => "v0", "state" => "ended", "dispatched_at" => "2026-12-22T08:00:01Z", "started_at" => "2026-12-22T08:00:50Z", "form" => "interactive",
             "vm" => vm, "cloned_at" => "2026-12-22T08:01:00Z", "ended_at" => "2026-12-22T08:01:10Z", "machine_lost" => "machine lost" }

    got = get_run(run).json
    returned = get_run(run.merge("executions" => [ lost, *run["executions"] ])).json

    assert_equal %w[attach shell root_shell herdr_via ready start_steps data_disk run], got.keys.first(8)
    assert_equal [ "ssh #{vm} -t sudo -u agent hc attach shell", "ssh #{vm} -t sudo -n -iu agent", "ssh #{vm} -t sudo -n -i",
                   "ssh #{vm} -T sudo -n -u agent -H hc connect #", true ], got.values_at("attach", "shell", "root_shell", "herdr_via", "ready")
    steps = ->(answer) { answer["start_steps"].map { |s| [ s["name"], s["time"], s["seconds"] ] } }
    assert_equal [ [ "queued", "2026-12-22T08:00:00Z", nil ], [ "VM ready", "2026-12-22T08:01:30Z", 90 ], [ "cloned", "2026-12-22T08:01:40Z", 10 ],
                   [ "setup returned", "2026-12-22T08:01:43Z", 3 ], [ "shell ready", "2026-12-22T08:01:44Z", 1 ] ], steps.(got)
    assert_equal [ [ "queued", "2026-12-22T08:00:00Z", nil ], [ "VM ready", "2026-12-22T08:00:50Z", 50 ], [ "cloned", "2026-12-22T08:01:00Z", 10 ],
                   [ "setup returned", "2026-12-22T08:01:43Z", 43 ], [ "shell ready", "2026-12-22T08:01:44Z", 1 ] ], steps.(returned),
      "each step has the first time that an Execution reached it"
    assert_equal [ "data-#{run["id"]}", true, true, false ], got["data_disk"].values_at("name", "new", "used", "next")
    assert_equal [ "environment", "dev-us-east1", vm ], got["run"].values_at("run_kind", "machine_kind", "vm")
  end

  test "get_run gives a Run from before the detail with what is not recorded, and not as empty" do
    run = shared_run("from_before")

    got = get_run(run).json

    assert_equal 12, got["events_missing"]
    assert_equal [], got["events"]
    assert_equal [ "sonnet", "low", true, true ], got["run"].values_at("model", "effort", "last_event_estimated", "closed")
    assert got["report"].key?("time")
    assert_nil got.dig("report", "time")
    assert_equal [ "done", "The page shows the date.", "o2" ], got["report"].values_at("outcome", "summary", "execution_id")
    assert_equal %w[o1 o2], got["executions"].pluck("id")
    description = McpTools::GetRun.description
    %w[events_missing last_event_estimated].each { |name| assert_match(/\b#{name}\b/, description) }
    assert_no_match "from its run events in the Agent Project", description
  end

  test "get_run gives the Run when EventStore is down, and says only that its Agent sessions cannot be read" do
    WebMock.reset!
    stub_request(:any, /\A#{Regexp.escape(EventStore.base_url)}/).to_timeout

    got = get_run(shared_run("task")).json

    assert_equal "taken_over", got.dig("run", "state")
    assert_equal [ 4, "done", 15 ], [ got["executions"].size, got.dig("report", "outcome"), got["events"].size ]
    assert_nil got["task_lists"]
    assert_match "EventStore can't read the Agent sessions of the Run", got["task_lists_error"]
  end

  test "a Run that the Dispatcher does not have is not found, also with an older Dispatcher" do
    stub_no_run(DISPATCHER, "nope")

    assert_equal "No Run nope in acme. list_runs lists them.", get_run_error("nope")
    assert_not_requested :get, "#{DISPATCHER}/api/v1/status"
  end

  test "get_run says why the Dispatcher gives no Run: the Factory is off, no answer, a refusal, or an older Dispatcher" do
    stub_request(:get, run_read(DISPATCHER, "r1")).to_timeout
    assert_match(/\AKitchen is unreachable: The Dispatcher at #{Regexp.escape(DISPATCHER)} did not answer in time/, get_run_error("r1"))

    stub_request(:get, run_read(DISPATCHER, "r1"))
      .to_return(status: 403, headers: JSON_TYPE, body: { error: "this Dispatcher serves the Organization beta, not acme" }.to_json)
    assert_equal "The Dispatcher refused the read: This Dispatcher serves the Organization beta, not acme", get_run_error("r1")

    stub_old_run_read(DISPATCHER, "r1")
    assert_equal "The Dispatcher needs an upgrade: The Dispatcher at #{DISPATCHER} is v0.35.1. This tool needs v0.36.0 or later.", get_run_error("r1")

    @acme.update!(dispatcher_url: nil)
    assert_equal "The Factory is off: The Organization acme has no Dispatcher URL. An Instance admin sets it in Settings → Instance.", get_run_error("r1")
    assert_no_run_read_from_event_store
  end

  test "get_run reads the Dispatcher of the Organization that the call names, and refuses an Organization that is not the user's" do
    beta = create(:organization, slug: "beta", dispatcher_url: "http://10.100.0.4:7610")
    create(:organization_user, organization: beta, user: @user, role: :member)
    stub_agent_sessions(create(:project, organization: beta, name: "Agent sessions", slug: "agent-sessions", agent: true))
    create(:organization, slug: "theirs", dispatcher_url: DISPATCHER)
    run = shared_run("task")
    stub_run_read(beta.dispatcher_url, run)

    got = call_tool(:get_run, user: @user, run: run["id"], organization: "beta")
    refused = call_tool(:get_run, user: @user, run: run["id"], organization: "theirs")

    assert_not got.error?, got.text
    assert_equal "taken_over", got.json.dig("run", "state")
    assert_run_reads beta.dispatcher_url, run["id"], [ { "detail" => "1" } ], user: @user, organization: beta
    assert refused.error?
    assert_match "No Organization theirs among yours", refused.text
    assert_not_requested :any, %r{\A#{Regexp.escape(DISPATCHER)}}
  end
end
