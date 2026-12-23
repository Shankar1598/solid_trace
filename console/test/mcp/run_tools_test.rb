# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class McpRunToolsTest < ActiveSupport::TestCase
  include McpTestHelper
  include DispatcherRunsHelper

  DISPATCHER = "http://10.100.0.3:8080"

  setup do
    @user = create(:user)
    @acme = create(:organization, slug: "acme")
    create(:organization_user, organization: @acme, user: @user, role: :member)
    @agent = create(:project, organization: @acme, name: "Agent sessions", slug: "agent-sessions", agent: true)
    @checkout = create(:project, organization: @acme, name: "Checkout", slug: "checkout")
    create(:project, organization: create(:organization, slug: "theirs"), slug: "secret")
    travel_to Time.utc(2026, 11, 15, 12, 0, 0)
  end

  OLD_COLUMNS = %w[id state reason active run_kind machine_kind vm project title trigger actor pr_url pr_outcome executions last_event_at link summary question].freeze
  NEW_COLUMNS = %w[stage tickets tickets_done last_event_estimated].freeze

  test "list_runs lists the Runs of the last 30 days as the Dispatcher gives them, and EventStore gets no Run read" do
    factory_on
    stub_dispatcher_runs(DISPATCHER)

    got = call_tool(:list_runs, user: @user)

    assert_not got.error?, got.text
    assert_equal({ "from" => Time.utc(2026, 10, 16, 12), "to" => Time.utc(2026, 11, 15, 12), "limit" => "25" }, list_query)
    assert_no_run_read_from_event_store
    assert_equal shared_run_rows.pluck("id"), got.rows("runs").pluck("id")
    columns = got.json.dig("runs", "columns").pluck("name")
    assert_equal OLD_COLUMNS, columns - NEW_COLUMNS, "repository, folder, base branch and closed are for get_run"
    assert_equal NEW_COLUMNS.sort, (columns & NEW_COLUMNS).sort
    assert_equal false, got.json["more"]
    assert_not_includes got.json, "reports_missing"
    assert_equal "http://console.test/acme/runs?range=30d&view=list", got.link
  end

  test "list_runs gives each field of a Run, with its stage, its ticket counts and its question" do
    factory_on
    stub_dispatcher_runs(DISPATCHER)

    rows = call_tool(:list_runs, user: @user).rows("runs").index_by { |row| row["id"] }

    assert_equal shared_run_rows.pluck("id").sort, rows.keys.sort
    waiting = rows["runwaitsperson01"]
    assert_equal({ "state" => "waiting_on_person", "reason" => "needs a person", "active" => true, "run_kind" => "task", "machine_kind" => nil,
                   "vm" => nil, "project" => "shop", "title" => "Fix the cart total", "trigger" => "person", "actor" => "Ana", "executions" => 2,
                   "last_event_at" => "2026-12-22T10:00:00.123Z", "link" => "http://console.test/acme/runs/runwaitsperson01",
                   "summary" => "Two price rules fit.", "question" => "Which rule wins?", "stage" => "build", "tickets" => 6, "tickets_done" => 2 },
      waiting.slice("state", "reason", "active", "run_kind", "machine_kind", "vm", "project", "title", "trigger", "actor", "executions",
        "last_event_at", "link", "summary", "question", "stage", "tickets", "tickets_done"))
    assert_not waiting["last_event_estimated"]
    assert_equal [ "https://bitbucket.org/example/shop/pull-requests/8", "merged", false, "Nightly fixes" ],
      rows["runmerged0000001"].values_at("pr_url", "pr_outcome", "active", "actor")
    assert_equal [ nil, nil ], rows["runfailed0000001"].values_at("tickets", "tickets_done"), "a Run with no Build tickets has no count, not 0"
    assert_equal true, rows["runfailed0000001"]["last_event_estimated"]
    assert_equal [ 3, 3 ], rows["runopenpr0000001"].values_at("tickets", "tickets_done")
  end

  test "list_runs leaves out the stage and the ticket counts when no Run has them" do
    factory_on
    stub_dispatcher_runs(DISPATCHER, runs: [ dispatcher_row("r1"), dispatcher_row("r2") ])

    got = call_tool(:list_runs, user: @user)

    assert_equal %w[r1 r2], got.rows("runs").pluck("id")
    assert_empty got.json.dig("runs", "columns").pluck("name") & %w[stage tickets tickets_done summary question machine_kind vm]
  end

  test "the description of list_runs names the new columns, and no missing reports" do
    description = McpTools::ListRuns.description

    NEW_COLUMNS.each { |column| assert_match(/\b#{column}\b/, description) }
    assert_no_match "reports_missing", description
    assert_no_match "run events in the Agent Project", description
  end

  test "list_runs passes the Project and state filters and the range, and keeps them in the link" do
    factory_on
    stub_dispatcher_runs(DISPATCHER, runs: [], more: true)

    got = call_tool(:list_runs, user: @user, project: "checkout", state: "waiting_on_person", range: "7d", limit: 20)

    assert_not got.error?, got.text
    assert_equal({ "from" => Time.utc(2026, 11, 8, 12), "to" => Time.utc(2026, 11, 15, 12), "project" => "checkout",
                   "state" => "waiting_on_person", "limit" => "20" }, list_query)
    assert_equal [], got.rows("runs")
    assert_equal true, got.json["more"]
    assert_equal "http://console.test/acme/runs?project=checkout&range=7d&state=waiting_on_person&view=list", got.link
  end

  test "list_runs says that the Factory is off for an Organization with no Dispatcher URL" do
    stub_event_store_runs

    got = call_tool(:list_runs, user: @user)

    assert got.error?
    assert_equal "The Factory is off: The Organization acme has no Dispatcher URL. An Instance admin sets it in Settings → Instance.", got.text
    assert_no_run_read_from_event_store
  end

  test "list_runs says that Kitchen is unreachable, with the Dispatcher's address" do
    factory_on
    stub_request(:get, "#{DISPATCHER}/api/v1/runs").with(query: hash_including({})).to_timeout

    got = call_tool(:list_runs, user: @user)

    assert got.error?
    assert_equal "Kitchen is unreachable: The Dispatcher at #{DISPATCHER} did not answer in time. Check that it runs and that Console " \
                 "can reach it at this URL.", got.text
  end

  test "list_runs gives the Dispatcher's refusal" do
    factory_on
    stub_request(:get, "#{DISPATCHER}/api/v1/runs").with(query: hash_including({}))
      .to_return(status: 403, headers: { "Content-Type" => "application/json" },
                 body: { error: "this Dispatcher serves the Organization beta, not acme" }.to_json)

    got = call_tool(:list_runs, user: @user)

    assert got.error?
    assert_equal "The Dispatcher refused the read: This Dispatcher serves the Organization beta, not acme", got.text
  end

  test "list_runs says that an older Dispatcher needs an upgrade, and gives none of its Runs" do
    factory_on
    stub_old_dispatcher(DISPATCHER)

    got = call_tool(:list_runs, user: @user)

    assert got.error?
    assert_equal "The Dispatcher needs an upgrade: The Dispatcher at #{DISPATCHER} is v0.35.1. This tool needs v0.36.0 or later.", got.text
  end

  test "list_runs reads the Dispatcher of the Organization that the call names" do
    beta = create(:organization, slug: "beta", dispatcher_url: "http://10.100.0.4:7610")
    create(:organization_user, organization: beta, user: @user, role: :member)
    create(:project, organization: beta, name: "Agent sessions", slug: "agent-sessions", agent: true)
    factory_on
    stub_dispatcher_runs(DISPATCHER, runs: [ dispatcher_row("ours") ])
    stub_dispatcher_runs(beta.dispatcher_url, runs: [ dispatcher_row("theirs") ])

    got = call_tool(:list_runs, user: @user, organization: "beta")

    assert_equal [ "theirs" ], got.rows("runs").pluck("id")
    dispatcher_list_query(beta.dispatcher_url, user: @user, organization: beta)
    assert_not_requested :any, %r{\A#{Regexp.escape(DISPATCHER)}}
  end

  test "list_runs refuses a Project outside the Organization, the Agent Project, and a state that is not one" do
    factory_on
    assert_match "No Project secret", call_tool(:list_runs, user: @user, project: "secret").text
    assert_match "No Project agent-sessions", call_tool(:list_runs, user: @user, project: "agent-sessions").text
    assert call_tool(:list_runs, user: @user, state: "closed").error?
  end

  test "both tools say so when the Organization has no Agent Project" do
    @agent.destroy!

    [ call_tool(:list_runs, user: @user), call_tool(:get_run, user: @user, run: "r1") ].each do |got|
      assert got.error?
      assert_match "Agent sessions are off", got.text
    end
  end

  test "get_run answers the Run's fields, Executions, last report with its checks, and events" do
    asked = stub_run("r1", summary("r1", state: "done", seq: 5, kind: "report", executions: 2,
                                         pr: { "url" => "https://bitbucket.org/acme/shop/pull-requests/9", "outcome" => "" }, active: true),
      [ event(1, "2026-11-15T10:00:00Z", "created"),
        event(2, "2026-11-15T10:00:05Z", "execution_started", "execution.id" => "x1", "execution.account" => "acct-1", "execution.vm" => "vm-a"),
        event(3, "2026-11-15T10:20:05Z", "execution_ended", "execution.id" => "x1", "execution.reason" => "needs a person",
              "execution.exit_code" => 0, "execution.account" => "acct-1", "execution.vm" => "vm-a"),
        event(4, "2026-11-15T10:30:00Z", "execution_started", "execution.id" => "x2", "execution.account" => "acct-2", "execution.vm" => "vm-b",
              "actor.kind" => "person", "actor.id" => "8", "actor.name" => "Bo"),
        event(5, "2026-11-15T10:40:00Z", "report", "execution.id" => "x2", "report.outcome" => "done", "report.summary" => "Fixed the total.",
              "report.checks" => [ { "command" => "bin/rails test", "exit_status" => 0, "time" => "2026-11-15T10:39:00Z", "output_tail" => "12 runs, 0 failures" },
                                   { "command" => "bun run lint", "exit_status" => 1, "output_tail" => "1 error" } ],
              "report.artifacts" => [ "artifacts/report.md", "artifacts/cart.png" ]) ])

    got = call_tool(:get_run, user: @user, run: "r1")

    assert_not got.error?
    assert_requested asked
    run = got.json["run"]
    assert_equal [ "r1", "done", "checkout", "bitbucket.org/acme/shop", "web", "main", 2, true ],
      run.values_at("id", "state", "project", "repository", "folder", "base_branch", "executions", "active")
    assert_equal({ "url" => "https://bitbucket.org/acme/shop/pull-requests/9", "outcome" => "" }, run["pr"])

    first, second = got.json["executions"]
    assert_equal [ "x1", "2026-11-15T10:00:05.000Z", "2026-11-15T10:20:05.000Z", 1200, "needs a person", 0, "acct-1", "vm-a" ],
      first.values_at("id", "started_at", "ended_at", "duration_seconds", "reason", "exit_code", "account", "vm")
    assert_equal [ "x2", nil, nil, "acct-2", "vm-b" ], second.values_at("id", "ended_at", "duration_seconds", "account", "vm")
    assert_equal({ "kind" => "person", "id" => "8", "name" => "Bo" }, second["actor"])

    report = got.json["report"]
    assert_equal [ "done", "Fixed the total.", "x2", [ "artifacts/report.md", "artifacts/cart.png" ] ],
      report.values_at("outcome", "summary", "execution_id", "artifacts")
    assert_equal [ [ "bin/rails test", "pass", "12 runs, 0 failures" ], [ "bun run lint", "fail", "1 error" ] ],
      report["checks"].map { |check| check.values_at("command", "result", "output_tail") }

    assert_equal [ 1, 2, 3, 4, 5 ], got.json["events"].map { |e| e["seq"] }
    details = got.json["events"].map { |e| e["details"] }
    assert_equal({}, details[0])
    assert_equal({ "execution.account" => "acct-1", "execution.vm" => "vm-a" }, details[1])
    assert_equal({ "execution.reason" => "needs a person", "execution.exit_code" => 0, "execution.account" => "acct-1",
                   "execution.vm" => "vm-a" }, details[2])
    assert_equal "http://console.test/acme/runs/r1", got.link
  end

  CART = "0b6c2f1e-6a51-4c8e-9a3d-0f6d1c2b3a41"
  NO_LIST = "7d1e5a90-2c4b-4f7a-8e61-5b3c9d0a2e17"
  SHOP = "3f2b8c14-9d60-4e1a-b7c5-0a8e6f1d2c93"
  TASK = { "id" => "t1", "title" => "Read the parser", "state" => "queued", "added_at" => "2026-11-15T10:00:00Z" }.freeze

  test "get_run gives the whole list of Agent tasks of each Agent session of the Run that has one, or why it cannot" do
    stub_run("r1", summary("r1", state: "running", active: true),
      [ event(1, "2026-11-15T10:00:00Z", "execution_started", "execution.id" => "x1", "agent.session_id" => CART),
        event(2, "2026-11-15T10:10:00Z", "report", "execution.id" => "x1", "agent.session_id" => CART),
        event(3, "2026-11-15T10:20:00Z", "execution_started", "execution.id" => "x2", "agent.session_id" => NO_LIST),
        event(4, "2026-11-15T10:30:00Z", "execution_started", "execution.id" => "x3", "agent.session_id" => SHOP) ])
    json = { "Content-Type" => "application/json" }
    rows = stub_request(:post, "#{EventStore.base_url}/api/#{@agent.id}/agent-sessions/by-id")
      .with(body: { session_ids: [ CART, NO_LIST, SHOP ] }.to_json)
      .to_return(status: 200, headers: json, body: { agent_sessions: [
        { id: NO_LIST }, { id: CART, task_list: { queued: 1, changed_at: "2026-11-15T10:00:00Z" }, task_list_version: 4 },
        { id: SHOP, task_list: { queued: 1, changed_at: "2026-11-15T10:31:00Z" }, task_list_version: 1 }
      ] }.to_json)
    line = stub_request(:post, "#{EventStore.base_url}/api/#{@agent.id}/agent-sessions/#{CART}/line")
      .with(body: { path: "#{CART}/solidtrace/tasks.json", version: 4, offset: 0 }.to_json)
      .to_return({ status: 200, headers: json, body: { line: { version: 1, next: 2, tasks: [ TASK ] }.to_json, cut: false }.to_json },
                 { status: 500, body: "boom" })
    stub_request(:post, "#{EventStore.base_url}/api/#{@agent.id}/agent-sessions/#{SHOP}/line")
      .with(body: { path: "#{SHOP}/solidtrace/tasks.json", version: 1, offset: 0 }.to_json)
      .to_return(status: 200, headers: json, body: { line: { version: 1, next: 2, tasks: [ TASK ] }.to_json, cut: false }.to_json)

    got = call_tool(:get_run, user: @user, run: "r1")

    assert_requested rows, times: 1
    assert_requested line, times: 1
    assert_equal [ { "agent_session" => CART, "changed_at" => "2026-11-15T10:00:00Z", "tasks" => [ TASK ] },
                   { "agent_session" => SHOP, "changed_at" => "2026-11-15T10:31:00Z", "tasks" => [ TASK ] } ], got.json["task_lists"]

    failed = call_tool(:get_run, user: @user, run: "r1")
    assert_not failed.error?
    assert_equal [ [ CART, nil ], [ SHOP, [ TASK ] ] ], failed.json["task_lists"].map { |l| l.values_at("agent_session", "tasks") }
    assert_match "EventStore can't read the Agent tasks", failed.json["task_lists"].first["tasks_error"]
  end

  test "get_run answers the Run when EventStore cannot give its Agent sessions" do
    stub_run("r1", summary("r1", state: "running", active: true),
      [ event(1, "2026-11-15T10:00:00Z", "execution_started", "execution.id" => "x1", "agent.session_id" => CART) ])
    [ { status: 500, body: "boom" },
      { status: 400, headers: { "Content-Type" => "application/json" }, body: { error: "session_ids is too long" }.to_json } ].each do |answer|
      stub_request(:post, "#{EventStore.base_url}/api/#{@agent.id}/agent-sessions/by-id").to_return(**answer)

      got = call_tool(:get_run, user: @user, run: "r1")

      assert_not got.error?
      assert_equal "r1", got.json.dig("run", "id")
      assert_nil got.json["task_lists"]
      assert_match "EventStore can't read the Agent sessions of the Run", got.json["task_lists_error"]
    end
  end

  test "get_run answers the last of two reports, and each exit code as a number or nil" do
    stub_run("r1", summary("r1", state: "done", seq: 7, kind: "report", executions: 2),
      [ event(1, "2026-11-15T10:00:00Z", "execution_started", "execution.id" => "x1"),
        event(2, "2026-11-15T10:10:00Z", "report", "execution.id" => "x1", "report.outcome" => "waiting", "report.summary" => "Asked a question.",
              "report.question" => "Which currency?", "report.checks" => [ { "command" => "bin/rails test", "exit_status" => 1 } ]),
        event(3, "2026-11-15T10:11:00Z", "execution_ended", "execution.id" => "x1", "execution.reason" => "killed", "execution.exit_code" => "137"),
        event(4, "2026-11-15T10:30:00Z", "execution_started", "execution.id" => "x2"),
        event(5, "2026-11-15T10:40:00Z", "report", "execution.id" => "x2", "report.outcome" => "done", "report.summary" => "Fixed the total.",
              "report.checks" => [ { "command" => "bun run lint", "exit_status" => 0 } ]),
        event(6, "2026-11-15T10:41:00Z", "execution_ended", "execution.id" => "x2", "execution.reason" => "lost") ])

    got = call_tool(:get_run, user: @user, run: "r1")

    report = got.json["report"]
    assert_equal [ "x2", "done", "Fixed the total.", nil ], report.values_at("execution_id", "outcome", "summary", "question")
    assert_equal [ [ "bun run lint", "pass" ] ], report["checks"].map { |check| check.values_at("command", "result") }

    first, second = got.json["executions"]
    assert_kind_of Integer, first["exit_code"]
    assert_equal 137, first["exit_code"]
    assert_nil second["exit_code"]
  end

  test "get_run answers no report while the Run has none, and a tool error for a Run that has no events" do
    stub_run("r2", summary("r2", state: "queued", kind: "queued"), [ event(1, "2026-11-15T10:00:00Z", "created") ])
    got = call_tool(:get_run, user: @user, run: "r2")
    assert_nil got.json["report"]
    assert_equal [], got.json["executions"]
    assert_equal [], got.json["task_lists"]

    stub_request(:get, "#{EventStore.base_url}/api/#{@agent.id}/runs/nope").to_return(status: 404, body: { error: "No such Run" }.to_json)
    got = call_tool(:get_run, user: @user, run: "nope")
    assert got.error?
    assert_match "No Run nope", got.text
    assert_match "list_runs", got.text
  end

  test "a Run id that cannot be one is a tool error with no read" do
    got = call_tool(:get_run, user: @user, run: "../x")
    assert got.error?
    assert_not_requested :get, /runs/
  end

  test "list_runs refuses an Organization that is not the user's, and its Dispatcher gets no read" do
    Organization.find_by!(slug: "theirs").update!(dispatcher_url: DISPATCHER)

    got = call_tool(:list_runs, user: @user, organization: "theirs")

    assert got.error?
    assert_match "No Organization theirs among yours", got.text
    assert_not_requested :any, %r{\A#{Regexp.escape(DISPATCHER)}}
  end

  test "both tools only read, and the Dispatcher's tools change a Run; only stop_run is destructive" do
    assert McpTools::ListRuns.read_only?
    assert McpTools::GetRun.read_only?
    run_tools = McpServer::TOOLS.map(&:name_value).grep(/run/)
    assert_equal %w[get_run hand_back_run interrupt_run list_runs message_run run_monitor run_sql start_run stop_run], run_tools.sort
    destructive = [ McpTools::MessageRun, McpTools::InterruptRun, McpTools::StopRun ].select { |tool| tool.annotations_value.destructive_hint }
    assert_equal [ McpTools::StopRun ], destructive
  end

  test "list_runs gives each Run's kind, and the machine kind and VM of a dev environment" do
    factory_on
    environment = shared_run_rows.find { |row| row["kind"] == "environment" }
    stub_dispatcher_runs(DISPATCHER, runs: [ environment, dispatcher_row("r2", state: "done", active: false) ])

    got = call_tool(:list_runs, user: @user)

    assert_equal [ [ "environment", "dev-us-east1", "env-runtakenover0001" ], [ "task", nil, nil ] ],
      got.rows("runs").map { |row| row.values_at("run_kind", "machine_kind", "vm") }
    assert_not_includes got.json.dig("runs", "columns").pluck("name"), "kind"
    assert_match "run_kind (task, or environment for a dev environment", McpTools::ListRuns.description
  end

  test "get_run gives a dev environment's attach command first, whether its shell is ready, and its start steps" do
    events = [ event(1, "2026-11-15T10:00:00Z", "created"), event(2, "2026-11-15T10:00:00Z", "queued"),
               event(3, "2026-11-15T10:00:00Z", "take_over", "run.started_interactive" => true),
               event(4, "2026-11-15T10:01:30Z", "execution_started", "execution.id" => "x1", "execution.vm" => "env-r1",
                     "execution.form" => "interactive", "execution.attach" => "ssh env-r1 -t sudo -u agent hc attach shell",
                     "execution.shell" => "ssh env-r1 -t sudo -n -iu agent", "execution.root_shell" => "ssh env-r1 -t sudo -n -i",
                     "execution.herdr_via" => "ssh env-r1 -T sudo -n -u agent -H hc connect #"),
               event(5, "2026-11-15T10:01:40Z", "start_step", "execution.id" => "x1", "step.name" => "cloned", "step.seconds" => 10.2),
               event(6, "2026-11-15T10:01:43Z", "start_step", "execution.id" => "x1", "step.name" => "setup returned", "step.seconds" => 13.1) ]
    ready = event(7, "2026-11-15T10:01:44Z", "start_step", "execution.id" => "x1", "step.name" => "shell ready", "step.seconds" => 14.0)
    run = summary("r1", state: "taken_over", active: true, run_kind: "environment").merge("machine_kind" => "dev-us-east1", "vm" => "env-r1")

    stub_run("r1", run, events)
    starting = call_tool(:get_run, user: @user, run: "r1").json
    stub_run("r1", run, events + [ ready ])
    got = call_tool(:get_run, user: @user, run: "r1").json
    stub_run("r1", run.merge("state" => "stopped", "active" => false),
      events + [ ready, event(8, "2026-11-15T11:00:00Z", "execution_ended", "execution.id" => "x1", "execution.reason" => "stopped") ])
    ended = call_tool(:get_run, user: @user, run: "r1").json

    assert_equal %w[attach shell root_shell herdr_via ready start_steps run], got.keys.first(7), "the commands come first"
    assert_equal [ "ssh env-r1 -t sudo -u agent hc attach shell", false ], starting.values_at("attach", "ready"), "the clone and the setup are done, the shell is not ready"
    assert_equal [ "ssh env-r1 -t sudo -u agent hc attach shell", "ssh env-r1 -t sudo -n -iu agent", "ssh env-r1 -t sudo -n -i",
                   "ssh env-r1 -T sudo -n -u agent -H hc connect #", true ], got.values_at("attach", "shell", "root_shell", "herdr_via", "ready")
    assert_equal [ "ssh env-r1 -t sudo -n -iu agent", "ssh env-r1 -T sudo -n -u agent -H hc connect #" ],
      got["executions"].first.values_at("shell", "herdr_via"), "the Execution has the commands too"
    assert_equal [ [ "queued", "2026-11-15T10:00:00Z", nil ], [ "VM ready", "2026-11-15T10:01:30Z", 90 ], [ "cloned", "2026-11-15T10:01:40Z", 10 ],
                   [ "setup returned", "2026-11-15T10:01:43Z", 3 ], [ "shell ready", "2026-11-15T10:01:44Z", 1 ] ],
      got["start_steps"].map { |s| s.values_at("name", "time", "seconds") }
    assert_equal [ "environment", "dev-us-east1", "env-r1" ], got["run"].values_at("run_kind", "machine_kind", "vm")
    assert_not got["run"].key?("kind"), "the kind of the last event is not a field of the Run"
    assert_equal [ nil, nil, nil, nil, false ], ended.values_at("attach", "shell", "root_shell", "herdr_via", "ready"),
      "an ended dev environment has no command"
    assert_not got.key?("data_disk"), "with the Factory off, no data disk"
  end

  test "get_run gives a dev environment's data disk as the Dispatcher gives it, from one read with the memory" do
    @acme.update!(dispatcher_url: DISPATCHER)
    run = summary("r1", state: "stopped", run_kind: "environment").merge("machine_kind" => "dev-us-east1", "vm" => "env-r1")
    stub_run("r1", run, [ event(1, "2026-11-15T10:00:00Z", "queued") ])
    read = stub_request(:get, "#{DISPATCHER}/api/v1/runs/r1").to_return(status: 200, headers: { "Content-Type" => "application/json" },
      body: { id: "r1", data_disk: { name: "data-r0", run: "r0", new: false, used: true, next: true,
                                     deletes_at: "2026-12-15T11:00:00Z" } }.to_json)

    got = call_tool(:get_run, user: @user, run: "r1").json

    assert_equal %w[attach shell root_shell herdr_via ready start_steps data_disk run], got.keys.first(8)
    assert_equal({ "name" => "data-r0", "run" => "r0", "new" => false, "used" => true, "next" => true,
                   "deletes_at" => "2026-12-15T11:00:00Z", "deleted_at" => nil }, got["data_disk"])
    assert_equal [], got["memory"]
    assert_requested read, times: 1
    assert_match "data_disk has name, run (the Run that made it), new", McpTools::GetRun.description
    assert_match(/used \(true when a VM used it.*next \(true\s+when the next dev environment/m, McpTools::GetRun.description)

    stub_request(:get, "#{DISPATCHER}/api/v1/runs/r1").to_timeout
    silent = call_tool(:get_run, user: @user, run: "r1")
    assert_not silent.error?
    assert_nil silent.json["data_disk"]
    assert_match "did not answer in time", silent.json["data_disk_error"]
  end

  BOARD_HEAD = "3f1c2ab9d8e7f6a5b4c3d2e1f0a9b8c7d6e5f4a3"

  def board_run
    agent = { kind: "agent", id: "ex_9" }
    { id: "r1", memory: [], stage: "build", head_commit: BOARD_HEAD, active: true,
      tickets: [
        { id: "T1", title: "Dispatcher", stage: "review", fail_count: 1, contract_commits: [ "9abcdef" ],
          test_commands: [ "go test ./dispatcher/" ], created_at: "2026-11-15T10:00:00Z", updated_at: "2026-11-15T10:20:00Z",
          last_check: { name: "", command: "go test ./dispatcher/", exit_status: 0, passed: true, started_at: "2026-11-15T10:19:00Z",
                        duration_ms: 1200, output: "", head_commit: BOARD_HEAD, clean: true } },
        { id: "T2", title: "Console", stage: "contract", fail_count: 0, contract_commits: [], test_commands: [],
          created_at: "2026-11-15T10:00:01Z", updated_at: "2026-11-15T10:00:01Z" }
      ],
      not_applied: [
        { event: "criteria", from: "build", to: "criteria", applied: false, actor: agent, at: "2026-11-15T10:05:00Z",
          reason: "the Run stage is build: it does not move back to criteria" },
        { ticket: "T2", event: "guard", from: "contract", to: "", applied: false, actor: agent, at: "2026-11-15T10:06:00Z",
          reason: "T2: guard is not legal in contract" }
      ],
      would_refuse: [
        { execution_id: "ex_9", head_commit: BOARD_HEAD, open_tickets: [ { id: "T1", stage: "review" }, { id: "T2", stage: "contract" } ],
          no_check_passed: false, refuses: true, at: "2026-11-15T10:21:00Z" }
      ] }
  end

  test "get_run gives a task Run's board while the Factory is on: the Run stage, the tickets with their stages, the changes that were not applied and the would-refuse rows" do
    @acme.update!(dispatcher_url: DISPATCHER)
    stub_run("r1", summary("r1", state: "running", active: true), [ event(1, "2026-11-15T10:00:00Z", "execution_started", "execution.id" => "x1") ])
    read = stub_request(:get, "#{DISPATCHER}/api/v1/runs/r1")
      .to_return(status: 200, headers: { "Content-Type" => "application/json" }, body: board_run.to_json)

    got = call_tool(:get_run, user: @user, run: "r1")

    assert_not got.error?
    board = got.json["board"]
    assert_kind_of Hash, board
    assert_equal [ true, "build", BOARD_HEAD ], board.values_at("active", "stage", "head_commit")
    assert_equal [ [ "T1", "review", 1 ], [ "T2", "contract", 0 ] ], board["tickets"].map { |t| t.values_at("id", "stage", "fail_count") }
    assert_equal [ true, BOARD_HEAD, true ], board.dig("tickets", 0, "last_check").values_at("passed", "head_commit", "clean")
    assert_nil board.dig("tickets", 1, "last_check")
    assert_equal [ "T2: guard is not legal in contract" ], board.dig("tickets", 1, "not_applied").map { |c| c["reason"] }
    assert_equal [ "the Run stage is build: it does not move back to criteria" ], board["not_applied"].map { |c| c["reason"] }
    assert_equal [ [ "ex_9", BOARD_HEAD, [ "T1", "T2" ], false, true ] ],
      board["would_refuse"].map { |r| [ *r.values_at("execution_id", "head_commit"), r["open_tickets"].map { |o| o["id"] }, *r.values_at("no_check_passed", "refuses") ] }
    assert_equal [], got.json["memory"]
    assert_requested read, times: 1
    %w[board board_error stage tickets fail_count last_check head_commit not_applied would_refuse open_tickets no_check_passed].each do |field|
      assert_match field, McpTools::GetRun.description
    end

    stub_request(:get, "#{DISPATCHER}/api/v1/runs/r1").to_timeout
    silent = call_tool(:get_run, user: @user, run: "r1")
    assert_not silent.error?
    assert silent.json.key?("board"), "board is null when the Dispatcher does not answer"
    assert_nil silent.json["board"]
    assert_match "did not answer in time", silent.json["board_error"].to_s
  end

  test "get_run gives no board with the Factory off or for a dev environment" do
    stub_run("r1", summary("r1", state: "running", active: true), [ event(1, "2026-11-15T10:00:00Z", "execution_started", "execution.id" => "x1") ])
    assert_not call_tool(:get_run, user: @user, run: "r1").json.key?("board"), "the Factory is off"

    @acme.update!(dispatcher_url: DISPATCHER)
    run = summary("r1", state: "stopped", run_kind: "environment").merge("machine_kind" => "dev-us-east1", "vm" => "env-r1")
    stub_run("r1", run, [ event(1, "2026-11-15T10:00:00Z", "queued") ])
    stub_request(:get, "#{DISPATCHER}/api/v1/runs/r1")
      .to_return(status: 200, headers: { "Content-Type" => "application/json" }, body: board_run.to_json)
    assert_not call_tool(:get_run, user: @user, run: "r1").json.key?("board"), "a dev environment"
  end

  test "get_run gives no attach command for a Closed dev environment, also when its last state is taken_over" do
    stub_run("r1", summary("r1", state: "taken_over", closed: true, run_kind: "environment"),
      [ event(1, "2026-11-15T10:00:00Z", "queued"),
        event(2, "2026-11-15T10:01:30Z", "execution_started", "execution.id" => "x1", "execution.vm" => "env-r1",
              "execution.form" => "interactive", "execution.attach" => "ssh -t env-r1 sudo -u agent hc attach shell"),
        event(3, "2026-11-15T10:01:44Z", "start_step", "execution.id" => "x1", "step.name" => "shell ready") ])

    got = call_tool(:get_run, user: @user, run: "r1").json

    assert_equal [ nil, false ], got.values_at("attach", "ready")
  end

  test "get_run gives a dev environment ready only when the shell of its live Execution is ready" do
    stub_run("r1", summary("r1", state: "taken_over", active: true, run_kind: "environment"),
      [ event(1, "2026-11-15T10:00:00Z", "start_step", "execution.id" => "x0", "step.name" => "shell ready"),
        event(2, "2026-11-15T10:01:30Z", "execution_started", "execution.id" => "x1", "execution.vm" => "env-r1",
              "execution.form" => "interactive", "execution.attach" => "ssh -t env-r1 sudo -u agent hc attach shell") ])

    got = call_tool(:get_run, user: @user, run: "r1").json

    assert_equal [ "ssh -t env-r1 sudo -u agent hc attach shell", false ], got.values_at("attach", "ready"), "the shell of another Execution was ready"
  end

  test "get_run gives a task Run its kind, and no attach command or start steps" do
    stub_run("r1", summary("r1", state: "running"), [ event(1, "2026-11-15T10:00:00Z", "execution_started", "execution.id" => "x1") ])

    got = call_tool(:get_run, user: @user, run: "r1").json

    assert_equal "task", got.dig("run", "run_kind")
    assert_equal [], got.keys & %w[attach ready start_steps]
    assert_equal "execution_started", got["events"].first["kind"], "an event keeps its own kind"
  end

  test "get_run gives the model and the effort that the person selected, and empty ones with no choice" do
    stub_run("r1", summary("r1", state: "running"),
      [ event(1, "2026-11-15T10:00:00Z", "created", "run.model" => "sonnet", "run.effort" => "low"),
        event(2, "2026-11-15T10:00:05Z", "execution_started", "execution.id" => "x1", "run.model" => "sonnet", "run.effort" => "low") ])

    got = call_tool(:get_run, user: @user, run: "r1").json

    assert_equal [ "sonnet", "low" ], got["run"].values_at("model", "effort")
    assert_equal({}, got["events"].last["details"], "the choice is a field of the Run, not a detail of each event")

    WebMock.reset!
    stub_run("r1", summary("r1", state: "running"), [ event(1, "2026-11-15T10:00:00Z", "created") ])
    assert_equal [ "", "" ], call_tool(:get_run, user: @user, run: "r1").json["run"].values_at("model", "effort")
  end

  test "get_run gives what Claude Code loaded in a harness_loaded event's details" do
    stub_run("r1", summary("r1", state: "running"),
      [ event(1, "2026-11-15T10:00:00Z", "harness_loaded", "execution.id" => "x1", "harness.model" => "claude-opus-5-5",
          "harness.effort" => "xhigh", "harness.plugins" => "pstack 0.15.51, solidtrace 0.33.0",
          "harness.skills" => "solidtrace:autobuild", "harness.agents" => "pstack:poteto-agent") ])

    got = call_tool(:get_run, user: @user, run: "r1").json["events"].first

    assert_equal "harness_loaded", got["kind"]
    assert_equal({ "harness.model" => "claude-opus-5-5", "harness.effort" => "xhigh", "harness.plugins" => "pstack 0.15.51, solidtrace 0.33.0",
                   "harness.skills" => "solidtrace:autobuild", "harness.agents" => "pstack:poteto-agent" },
      got["details"].slice("harness.model", "harness.effort", "harness.plugins", "harness.skills", "harness.agents"))
  end

  test "get_run gives the query_logs arguments of the Run Logs of the newest Execution that sent them" do
    stub_run("r1", summary("r1", state: "done", executions: 2),
      [ event(1, "2026-11-15T10:00:00Z", "execution_started", "execution.id" => "x1", "logs.project" => "old-logs"),
        event(2, "2026-11-15T10:05:00Z", "logs_stopped", "execution.id" => "x1", "logs.drain_seconds" => 1.5),
        event(3, "2026-11-15T10:05:01Z", "execution_ended", "execution.id" => "x1"),
        event(4, "2026-11-15T10:30:00Z", "execution_started", "execution.id" => "x2", "logs.project" => "run-logs"),
        event(5, "2026-11-15T10:40:00Z", "execution_ended", "execution.id" => "x2") ])

    got = call_tool(:get_run, user: @user, run: "r1").json

    assert_equal({ "project" => "run-logs", "query" => 'where run_id == "r1"', "from" => "2026-11-15T09:59:00.000Z",
                   "to" => "2026-11-15T10:41:00.000Z" }, got["logs"])
    assert_equal 1.5, got["events"][1].dig("details", "logs.drain_seconds")
  end

  test "get_run's logs range starts at the first Execution that had [logs] and ends at the end of the newest one, not at a later event" do
    stub_run("r1", summary("r1", state: "done", executions: 2, closed: true),
      [ event(1, "2026-11-15T10:00:00Z", "execution_started", "execution.id" => "x1"),
        event(2, "2026-11-15T10:10:00Z", "execution_ended", "execution.id" => "x1"),
        event(3, "2026-11-15T10:20:00Z", "execution_started", "execution.id" => "x2", "logs.project" => "run-logs"),
        event(4, "2026-11-15T10:40:00Z", "execution_ended", "execution.id" => "x2"),
        event(5, "2026-11-18T09:00:00Z", "pr_outcome", "run.pr.outcome" => "merged") ])

    got = call_tool(:get_run, user: @user, run: "r1").json["logs"]

    assert_equal [ "2026-11-15T10:19:00.000Z", "2026-11-15T10:41:00.000Z" ], got.values_at("from", "to")
  end

  test "get_run gives no logs for a Run whose Executions sent no Run Logs, and a live Run's range ends after now" do
    stub_run("r1", summary("r1", state: "running"), [ event(1, "2026-11-15T10:00:00Z", "execution_started", "execution.id" => "x1") ])
    assert_nil call_tool(:get_run, user: @user, run: "r1").json["logs"]

    stub_run("r2", summary("r2", state: "running"),
      [ event(1, "2026-11-15T10:00:00Z", "execution_started", "execution.id" => "x1", "logs.project" => "run-logs") ])
    assert_equal "2026-11-15T12:01:00.000Z", call_tool(:get_run, user: @user, run: "r2").json.dig("logs", "to")
  end

  test "get_run gives each Execution's form, and the attach command of a take-over" do
    stub_run("r1", summary("r1", state: "taken_over", kind: "execution_started", executions: 2),
      [ event(1, "2026-11-15T10:00:00Z", "execution_started", "execution.id" => "x1", "execution.vm" => "vm-a"),
        event(2, "2026-11-15T10:05:00Z", "execution_ended", "execution.id" => "x1", "execution.reason" => "taken over"),
        event(3, "2026-11-15T10:05:01Z", "take_over", "actor.name" => "Bo"),
        event(4, "2026-11-15T10:05:02Z", "execution_started", "execution.id" => "x2", "execution.vm" => "vm-a",
              "execution.form" => "interactive", "execution.attach" => "ssh -t vm-a sudo -u agent hc attach take-over") ])

    got = call_tool(:get_run, user: @user, run: "r1")

    assert_equal [ [ "x1", "headless", nil ], [ "x2", "interactive", "ssh -t vm-a sudo -u agent hc attach take-over" ] ],
      got.json["executions"].map { |e| e.values_at("id", "form", "attach") }
  end

  test "the tools that change a Run are listed only while the Factory is on, and not to a token that only reads or reads one Project" do
    writers = %w[hand_back_run interrupt_run message_run start_run stop_run]
    assert_empty listed_tools.map { |tool| tool[:name] } & writers

    @acme.update!(dispatcher_url: DISPATCHER)
    read = McpServer.build(user: @user, request_url: CONSOLE_URL, read_only: true).handle(
      { jsonrpc: "2.0", id: 1, method: "tools/list", params: {} })[:result][:tools].map { |tool| tool[:name] }
    limited = McpServer.build(user: @user, request_url: CONSOLE_URL, project: @checkout).handle(
      { jsonrpc: "2.0", id: 1, method: "tools/list", params: {} })[:result][:tools].map { |tool| tool[:name] }

    assert_equal writers, (listed_tools.map { |tool| tool[:name] } & writers).sort
    assert_empty read & writers
    assert_empty limited & writers
  end

  test "hand_back_run hands the Run back as the user, with the message or none, and links to its Run page" do
    @acme.update!(dispatcher_url: DISPATCHER)
    queued = { "id" => "r9", "state" => "taken_over", "reason" => "taken over by Ana", "project" => "checkout" }
    with_message = stub_dispatcher_hand_back("r9", { "text" => "Open the PR" }, queued)
    no_message = stub_dispatcher_hand_back("r9", {}, queued)

    first = call_tool(:hand_back_run, user: @user, run: "r9", message: "Open the PR")
    call_tool(:hand_back_run, user: @user, run: "r9")
    call_tool(:hand_back_run, user: @user, run: "r9", message: "  ")

    assert_requested with_message
    assert_requested no_message, times: 2
    assert_equal [ "r9", "taken_over" ], first.json.values_at("id", "state")
    assert_equal "http://console.test/acme/runs/r9", first.link
    assert_requested(:post, "#{DISPATCHER}/api/v1/runs/r9/hand-back", times: 3) do |request|
      token = Oauth::ConsoleToken.find_live(request.headers["Authorization"].to_s.delete_prefix("Bearer "))
      token && token.user == @user && token.organization == @acme
    end
  end

  test "hand_back_run gives the Dispatcher's refusal as a tool error, and refuses a Run id that is not one with no call" do
    @acme.update!(dispatcher_url: DISPATCHER)
    stub_request(:post, "#{DISPATCHER}/api/v1/runs/r9/hand-back").to_return(status: 409,
      headers: { "Content-Type" => "application/json" },
      body: { error: "the Run is running: only a taken-over Run can be handed back" }.to_json)

    refused = call_tool(:hand_back_run, user: @user, run: "r9")
    bad = call_tool(:hand_back_run, user: @user, run: "../stop")

    assert refused.error?
    assert_match "The Run is running: only a taken-over Run can be handed back", refused.text
    assert bad.error?
    assert_match "not a Run id", bad.text
    assert_requested :post, "#{DISPATCHER}/api/v1/runs/r9/hand-back", times: 1
  end

  test "message_run, interrupt_run and stop_run call the Dispatcher as the user, and link to the Run page" do
    @acme.update!(dispatcher_url: DISPATCHER)
    message = stub_dispatcher_post("r9", "messages", { "text" => "Also fix the tax" },
      { "id" => "m1", "run_id" => "r9", "accepted_at" => "2026-11-15T12:00:00Z", "continued" => true })
    interrupt = stub_dispatcher_post("r9", "interrupt", { "text" => "Stop, use the cart API" },
      { "run_id" => "r9", "execution_id" => "x1", "message_id" => "m2", "accepted_at" => "2026-11-15T12:00:00Z" })
    bare_interrupt = stub_dispatcher_post("r9", "interrupt", {},
      { "run_id" => "r9", "execution_id" => "x1", "accepted_at" => "2026-11-15T12:00:00Z" })
    stop = stub_request(:post, "#{DISPATCHER}/api/v1/runs/r9/stop").with { |sent| sent.body.blank? }
      .to_return(status: 200, headers: { "Content-Type" => "application/json" },
                 body: { id: "r9", state: "stopped", reason: "stopped by Ana", executions: [] }.to_json)

    sent = call_tool(:message_run, user: @user, run: "r9", message: " Also fix the tax\n")
    interrupted = call_tool(:interrupt_run, user: @user, run: "r9", message: "Stop, use the cart API")
    call_tool(:interrupt_run, user: @user, run: "r9")
    stopped = call_tool(:stop_run, user: @user, run: "r9")

    [ message, interrupt, bare_interrupt, stop ].each { |stub| assert_requested stub }
    assert_equal [ "m1", true ], sent.json.values_at("id", "continued")
    assert_equal [ "x1", "m2" ], interrupted.json.values_at("execution_id", "message_id")
    assert_equal [ "r9", "stopped" ], stopped.json.values_at("id", "state")
    assert_equal [ "http://console.test/acme/runs/r9" ] * 3, [ sent, interrupted, stopped ].map(&:link)
    assert_requested(:post, %r{\A#{DISPATCHER}/api/v1/runs/r9/}, times: 4) do |request|
      token = Oauth::ConsoleToken.find_live(request.headers["Authorization"].to_s.delete_prefix("Bearer "))
      token && token.user == @user && token.organization == @acme
    end
  end

  test "a token with no Organization lists no Factory tool while only an Organization that the user is not in has a Dispatcher" do
    Organization.find_by!(slug: "theirs").update!(dispatcher_url: DISPATCHER)
    factory_tools = McpServer::TOOLS.select(&:needs_factory?).map(&:name_value)

    assert_not_empty factory_tools
    assert_empty listed_tools.map { |tool| tool[:name] } & factory_tools

    @acme.update!(dispatcher_url: DISPATCHER)
    assert_equal factory_tools.sort, (listed_tools.map { |tool| tool[:name] } & factory_tools).sort
  end

  test "a user in two Organizations gets the Factory tools while one has a Dispatcher, and each call goes to its Organization's own" do
    beta = create(:organization, slug: "beta")
    create(:organization_user, organization: beta, user: @user, role: :member)
    @acme.update!(dispatcher_url: DISPATCHER)
    any = stub_request(:any, /.*/)

    names = McpServer.build(user: @user, request_url: CONSOLE_URL).handle(
      { jsonrpc: "2.0", id: 1, method: "tools/list", params: {} },
    ).dig(:result, :tools).map { |tool| tool[:name] }
    beta_only = McpServer.build(user: @user, request_url: CONSOLE_URL, organization: beta).handle(
      { jsonrpc: "2.0", id: 1, method: "tools/list", params: {} },
    ).dig(:result, :tools).map { |tool| tool[:name] }
    stopped = call_tool(:stop_run, user: @user, organization: "beta", run: "r9")

    assert_includes names, "stop_run"
    assert_not_includes beta_only, "stop_run"
    assert stopped.error?
    assert_equal "The Organization beta has no Dispatcher URL. An Instance admin sets it in Settings → Instance.", stopped.text
    assert_not_requested any
  end

  test "message_run, interrupt_run and stop_run give the Dispatcher's refusals as tool errors, and make no call for a Run id that is not one" do
    @acme.update!(dispatcher_url: DISPATCHER)
    refuse = ->(run, verb, status, error, sent = nil) do
      stub = stub_request(:post, "#{DISPATCHER}/api/v1/runs/#{run}/#{verb}")
      stub = stub.with { |request| JSON.parse(request.body) == sent } if sent
      stub.to_return(status: status, headers: { "Content-Type" => "application/json" }, body: { error: error }.to_json)
    end
    too_long = "x" * 65_537
    refuse.call("theirs", "messages", 404, "no Run theirs in this Organization")
    refuse.call("closed", "messages", 409, "the Run is closed (its PR is merged or declined, or it had no activity for 30 days): " \
                                            "a message cannot continue it; start a new Run")
    refuse.call("long", "messages", 400, "a message can have at most 64 KiB", { "text" => too_long })
    refuse.call("long", "interrupt", 400, "a message can have at most 64 KiB", { "text" => too_long })
    refuse.call("blank", "messages", 400, "a message needs a text", { "text" => "" })
    refuse.call("done", "interrupt", 409, "the Run is done: it has no live Execution to interrupt")
    refuse.call("done", "stop", 409, "the Run is done: only a queued, running, taken-over or waiting Run can be stopped")

    answers = {
      "No Run theirs in this Organization" => call_tool(:message_run, user: @user, run: "theirs", message: "Hi"),
      "The Run is closed" => call_tool(:message_run, user: @user, run: "closed", message: "Hi"),
      "A message can have at most 64 KiB" => call_tool(:message_run, user: @user, run: "long", message: too_long),
      "at most 64 KiB" => call_tool(:interrupt_run, user: @user, run: "long", message: too_long),
      "A message needs a text" => call_tool(:message_run, user: @user, run: "blank", message: " \n "),
      "The Run is done: it has no live Execution" => call_tool(:interrupt_run, user: @user, run: "done"),
      "The Run is done: only a queued" => call_tool(:stop_run, user: @user, run: "done"),
    }
    bad = [ call_tool(:message_run, user: @user, run: "../stop", message: "Hi"), call_tool(:interrupt_run, user: @user, run: "a/b"),
            call_tool(:stop_run, user: @user, run: "r 9") ]

    answers.each do |text, answer|
      assert answer.error?, text
      assert_match text, answer.text
    end
    bad.each { |answer| assert_match "not a Run id", answer.text }
    assert_requested :post, %r{\A#{DISPATCHER}/}, times: 7
  end

  test "message_run, interrupt_run and stop_run say when the Dispatcher does not answer in time" do
    @acme.update!(dispatcher_url: DISPATCHER)
    stub_request(:post, %r{\A#{DISPATCHER}/api/v1/runs/r9/}).to_timeout

    answers = [ call_tool(:message_run, user: @user, run: "r9", message: "Hi"), call_tool(:interrupt_run, user: @user, run: "r9"),
                call_tool(:stop_run, user: @user, run: "r9") ]

    answers.each do |answer|
      assert answer.error?
      assert_match "did not answer in time", answer.text
    end
  end

  test "the server instructions name message_run, interrupt_run, stop_run and how to use solidtrace wait only while the Factory is on" do
    off = McpServer.build(user: @user, request_url: CONSOLE_URL).instructions
    @acme.update!(dispatcher_url: DISPATCHER)
    on = McpServer.build(user: @user, request_url: CONSOLE_URL).instructions

    [ "message_run", "interrupt_run", "stop_run", "solidtrace wait", "as a background command", "run the wait again",
      "Keep the id of each Run that you answered", "Take out the id of each other Run" ].each do |name|
      assert_includes on, name
      assert_not_includes off, name
    end
  end

  test "start_run starts a Run as the user, headless or interactive, and links to its Run page" do
    @acme.update!(dispatcher_url: DISPATCHER)
    queued = { "id" => "r9", "state" => "queued", "reason" => "", "kind" => "task", "project" => "checkout", "prompt" => "Fix the cart" }
    headless = stub_dispatcher_start({ "project" => "checkout", "prompt" => "Fix the cart", "kind" => "task", "interactive" => false }, queued)
    interactive = stub_dispatcher_start(
      { "project" => "checkout", "prompt" => "Fix the cart", "branch" => "release/2.0", "kind" => "task", "interactive" => true },
      queued.merge("reason" => "queued to start in a terminal for Ana"))

    first = call_tool(:start_run, user: @user, project: "checkout", prompt: "Fix the cart")
    call_tool(:start_run, user: @user, project: "checkout", prompt: "Fix the cart", interactive: false)
    second = call_tool(:start_run, user: @user, project: "checkout", prompt: "Fix the cart", branch: "release/2.0", interactive: true)

    assert_requested headless, times: 2
    assert_requested interactive
    assert_equal [ "r9", "queued", "" ], first.json.values_at("id", "state", "reason")
    assert_equal "queued to start in a terminal for Ana", second.json["reason"]
    assert_equal "http://console.test/acme/runs/r9", first.link
    assert_requested(:post, "#{DISPATCHER}/api/v1/runs", times: 3) do |request|
      token = Oauth::ConsoleToken.find_live(request.headers["Authorization"].to_s.delete_prefix("Bearer "))
      token && token.user == @user && token.organization == @acme
    end
  end

  test "start_run sends the model and the effort only when they are given" do
    @acme.update!(dispatcher_url: DISPATCHER)
    queued = { "id" => "r9", "state" => "queued", "reason" => "", "kind" => "task", "project" => "checkout", "prompt" => "Fix the cart" }
    chosen = stub_dispatcher_start({ "project" => "checkout", "prompt" => "Fix the cart", "kind" => "task", "interactive" => false,
                                    "model" => "sonnet", "effort" => "high" }, queued)
    none = stub_dispatcher_start({ "project" => "checkout", "prompt" => "Fix the cart", "kind" => "task", "interactive" => false }, queued)

    got = call_tool(:start_run, user: @user, project: "checkout", prompt: "Fix the cart", model: " sonnet ", effort: "high")
    call_tool(:start_run, user: @user, project: "checkout", prompt: "Fix the cart", model: " ", effort: "")

    assert_not got.error?, got.text
    assert_requested chosen
    assert_requested none
  end

  test "start_run sends only the model, or only the effort, when only one is given" do
    @acme.update!(dispatcher_url: DISPATCHER)
    queued = { "id" => "r9", "state" => "queued", "reason" => "", "kind" => "task", "project" => "checkout", "prompt" => "Fix the cart" }
    task = { "project" => "checkout", "prompt" => "Fix the cart", "kind" => "task", "interactive" => false }
    model = stub_dispatcher_start(task.merge("model" => "sonnet"), queued)
    effort = stub_dispatcher_start(task.merge("effort" => "low"), queued)

    call_tool(:start_run, user: @user, project: "checkout", prompt: "Fix the cart", model: "sonnet")
    call_tool(:start_run, user: @user, project: "checkout", prompt: "Fix the cart", effort: "low")

    assert_requested model
    assert_requested effort
  end

  test "start_run sends the model of a dev environment, and gives the Dispatcher's refusal as a tool error" do
    @acme.update!(dispatcher_url: DISPATCHER)
    refused = stub_request(:post, "#{DISPATCHER}/api/v1/runs")
      .with { |sent| JSON.parse(sent.body).values_at("kind", "model") == [ "environment", "sonnet" ] }
      .to_return(status: 400, headers: { "Content-Type" => "application/json" },
        body: { error: "a dev environment takes no model and no effort: it has no agent" }.to_json)

    got = call_tool(:start_run, user: @user, project: "checkout", kind: "environment", machine_kind: "us-east1", model: "sonnet")

    assert_requested refused
    assert got.error?
    assert_equal "A dev environment takes no model and no effort: it has no agent", got.text
  end

  test "start_run gives the Dispatcher's refusal of an effort as a tool error" do
    @acme.update!(dispatcher_url: DISPATCHER)
    stub_request(:post, "#{DISPATCHER}/api/v1/runs").with { |sent| JSON.parse(sent.body)["effort"] == "huge" }
      .to_return(status: 400, headers: { "Content-Type" => "application/json" },
        body: { error: "effort must be one of low, medium, high, xhigh, max, not \"huge\"" }.to_json)

    got = call_tool(:start_run, user: @user, project: "checkout", prompt: "Fix the cart", effort: "huge")

    assert got.error?
    assert_equal "Effort must be one of low, medium, high, xhigh, max, not \"huge\"", got.text
  end

  test "start_run starts a dev environment on its machine kind with no prompt" do
    @acme.update!(dispatcher_url: DISPATCHER)
    started = stub_dispatcher_start({ "project" => "checkout", "kind" => "environment", "machine_kind" => "us-east1", "branch" => "develop",
                                     "interactive" => false },
      { "id" => "r7", "state" => "queued", "reason" => "queued to start in a terminal for Ana", "kind" => "environment",
        "machine_kind" => "dev-us-east1", "project" => "checkout", "prompt" => "" })

    got = call_tool(:start_run, user: @user, project: "checkout", kind: "environment", machine_kind: " us-east1 ", branch: "develop")

    assert_not got.error?, got.text
    assert_requested started
    assert_equal [ "r7", "environment", "dev-us-east1" ], got.json.values_at("id", "run_kind", "machine_kind")
    assert_not got.json.key?("kind"), "get_run and list_runs call the Run's kind run_kind"
    assert_equal "http://console.test/acme/runs/r7", got.link
  end

  test "start_run starts a fresh dev environment, and sends fresh only when it is true" do
    @acme.update!(dispatcher_url: DISPATCHER)
    queued = { "id" => "r8", "state" => "queued", "reason" => "", "kind" => "environment", "project" => "checkout", "prompt" => "" }
    fresh = stub_dispatcher_start({ "project" => "checkout", "kind" => "environment", "machine_kind" => "us-east1", "interactive" => false,
                                   "fresh" => true }, queued)

    got = call_tool(:start_run, user: @user, project: "checkout", kind: "environment", machine_kind: "us-east1", fresh: true)

    assert_not got.error?, got.text
    assert_requested fresh
    WebMock.reset!
    restores = stub_dispatcher_start({ "project" => "checkout", "kind" => "environment", "machine_kind" => "us-east1", "interactive" => false },
                                      queued)
    call_tool(:start_run, user: @user, project: "checkout", kind: "environment", machine_kind: "us-east1", fresh: false)
    assert_requested restores
  end

  test "start_run gives the kind of a task Run as run_kind" do
    @acme.update!(dispatcher_url: DISPATCHER)
    queued = { "id" => "r9", "state" => "queued", "reason" => "", "project" => "checkout", "prompt" => "Fix the cart" }
    stub_dispatcher_start({ "project" => "checkout", "prompt" => "Fix the cart", "kind" => "task", "interactive" => false },
      queued.merge("kind" => "task"))
    got = call_tool(:start_run, user: @user, project: "checkout", prompt: "Fix the cart").json
    assert_equal [ "task", false ], [ got["run_kind"], got.key?("kind") ]
  end

  test "start_run gives the Dispatcher's refusal of a dev environment as a tool error" do
    @acme.update!(dispatcher_url: DISPATCHER)
    stub_request(:post, "#{DISPATCHER}/api/v1/runs").with { |sent| JSON.parse(sent.body)["kind"] == "environment" }
      .to_return(status: 409, headers: { "Content-Type" => "application/json" },
        body: { error: "dev-us-east1 is full (15 of 15): stop one of your environments, or select another region" }.to_json)

    got = call_tool(:start_run, user: @user, project: "checkout", kind: "environment", machine_kind: "dev-us-east1")

    assert got.error?
    assert_match "is full (15 of 15): stop one of your environments, or select another region", got.text
  end

  test "start_run gives the Dispatcher's refusal of a dev environment with no Personal Bitbucket token whole, with the Account page" do
    @acme.update!(dispatcher_url: DISPATCHER)
    refusal = "a dev environment needs your Personal Bitbucket token, and you have none: " \
              "set it in Settings first (Console, Settings → Account: http://console.test/acme/settings/user)"
    stub_request(:post, "#{DISPATCHER}/api/v1/runs").to_return(status: 409, headers: { "Content-Type" => "application/json" },
      body: { error: refusal }.to_json)

    got = call_tool(:start_run, user: @user, project: "checkout", kind: "environment", machine_kind: "dev-us-east1")

    assert got.error?
    assert_equal refusal.upcase_first, got.text
    assert_match "no Personal Bitbucket token (the refusal gives the link", McpTools::StartRun.description
    assert_no_match "Claude token", McpTools::StartRun.description
  end

  test "start_run gives the Dispatcher's refusal as a tool error, and refuses another Organization's Project with no call" do
    @acme.update!(dispatcher_url: DISPATCHER)
    stub_request(:post, "#{DISPATCHER}/api/v1/runs").to_return(status: 400, headers: { "Content-Type" => "application/json" },
      body: { error: "the prompt is 65537 bytes; it is at most 64 KiB (65536 bytes)" }.to_json)

    long = call_tool(:start_run, user: @user, project: "checkout", prompt: "x" * 65_537)
    theirs = call_tool(:start_run, user: @user, project: "secret", prompt: "Fix it")

    assert long.error?
    assert_match "The prompt is 65537 bytes; it is at most 64 KiB", long.text
    assert theirs.error?
    assert_match "No Project secret", theirs.text
    assert_requested :post, "#{DISPATCHER}/api/v1/runs", times: 1
  end

  private

  def summary(id, state:, reason: "", seq: 3, kind: "execution_started", executions: 1, pr: { "url" => "", "outcome" => "" },
              active: false, closed: false, run_kind: "task")
    { "id" => id, "seq" => seq, "time" => "2026-11-15T11:00:00Z", "kind" => kind, "run_kind" => run_kind, "state" => state, "reason" => reason,
      "project" => "checkout", "repository" => "bitbucket.org/acme/shop", "folder" => "web", "trigger" => "cli",
      "title" => "Fix the cart total", "actor" => { "kind" => "person", "id" => "7", "name" => "Ana" }, "pr" => pr,
      "executions" => executions, "active" => active, "closed" => closed }
  end

  def event(seq, time, kind, extra = {})
    attributes = { "run.id" => "r1", "run.seq" => seq, "event.id" => "r1-#{seq}", "event.kind" => kind, "run.state" => "running",
                   "run.reason" => "", "factory.project" => "checkout", "repository" => "bitbucket.org/acme/shop", "folder" => "web",
                   "actor.kind" => "person", "actor.id" => "7", "actor.name" => "Ana", "run.base_branch" => "main",
                   "run.started_by.kind" => "person", "run.started_by.id" => "7", "run.started_by.name" => "Ana",
                   "file" => "runs/r1" }
    { "id" => "0190f0c0-0000-7000-8000-00000000000#{seq}", "time" => time, "level" => "info", "message" => "Run r1: #{kind}",
      "service" => "bitbucket.org/acme/shop", "attributes" => attributes.merge(extra) }
  end

  def factory_on
    @acme.update!(dispatcher_url: DISPATCHER)
    stub_event_store_runs
  end

  def list_query
    dispatcher_list_query(DISPATCHER, user: @user, organization: @acme)
  end

  def stub_dispatcher_start(request, run)
    stub_request(:post, "#{DISPATCHER}/api/v1/runs").with { |sent| JSON.parse(sent.body) == request }
      .to_return(status: 201, headers: { "Content-Type" => "application/json" }, body: run.to_json)
  end

  def stub_dispatcher_hand_back(id, request, run)
    stub_request(:post, "#{DISPATCHER}/api/v1/runs/#{id}/hand-back").with { |sent| JSON.parse(sent.body) == request }
      .to_return(status: 200, headers: { "Content-Type" => "application/json" }, body: run.to_json)
  end

  def stub_dispatcher_post(id, verb, request, answer)
    stub_request(:post, "#{DISPATCHER}/api/v1/runs/#{id}/#{verb}").with { |sent| JSON.parse(sent.body) == request }
      .to_return(status: 200, headers: { "Content-Type" => "application/json" }, body: answer.to_json)
  end

  def stub_run(id, run, events)
    stub_request(:get, "#{EventStore.base_url}/api/#{@agent.id}/runs/#{id}")
      .to_return(status: 200, body: { run: run, events: events }.to_json, headers: { "Content-Type" => "application/json" })
  end
end
