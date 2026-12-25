# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class RunPageTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper
  include RunDetailsHelper

  DISPATCHER = "http://10.100.0.3:8080"
  SESSION = "7d1e5a90-2c4b-4f7a-8e61-5b3c9d0a2e17"
  HEAD = "3f1c2ab9d8e7f6a5b4c3d2e1f0a9b8c7d6e5f4a3"

  setup do
    @organization = create(:organization, slug: "acme", dispatcher_url: DISPATCHER)
    @admin = create(:user, name: "Ada")
    create(:organization_user, organization: @organization, user: @admin, role: :admin)
    @member = create(:user, name: "Bob")
    create(:organization_user, organization: @organization, user: @member, role: :member)
    create(:project, organization: @organization, name: "Shop", slug: "shop")
    @project = AgentSessionsSettings.turn_on(organization: @organization, user: @admin,
      entries: [ "github.com/acme/shop" ], confirmed: "1").project
    travel_to Time.utc(2026, 10, 3, 12, 0, 0)
    stub_event_store_runs
  end

  def snapshot(state, reason: "", pr: { "url" => "", "outcome" => "" }, executions: 1)
    {
      "run.id" => "run_1", "run.state" => state, "run.reason" => reason, "run.trigger" => "cli",
      "run.title" => "Fix the cart total", "run.executions" => executions, "run.base_branch" => "develop",
      "run.pr.url" => pr["url"], "run.pr.outcome" => pr["outcome"], "factory.project" => "shop",
      "repository" => "bitbucket.org/acme/shop", "folder" => "web",
    }
  end

  def event(seq, time, kind, state, actor: { kind: "person", id: "7", name: "Ana" }, **details)
    attributes = snapshot(state).merge("run.seq" => seq, "event.kind" => kind, "event.id" => "run_1-#{seq}",
      "actor.kind" => actor[:kind], "actor.id" => actor[:id], "actor.name" => actor[:name])
    { id: "log-#{seq}", time: time, level: "info", message: "Run run_1: #{kind}", service: "bitbucket.org/acme/shop",
      attributes: attributes.merge(details.transform_keys(&:to_s)) }
  end

  def checks(lint_status: 1)
    [
      { name: "unit", command: "bun test", exit_status: 0, passed: true, started_at: "2026-10-03T10:20:00Z", output: "12 pass" },
      { name: "lint", command: "bun lint", exit_status: lint_status, passed: lint_status.zero?, started_at: "2026-10-03T10:21:00Z", output: "1 error" }
    ]
  end

  def events(report_checks: checks, last_state: "done")
    started = { "execution.id" => "x1", "execution.account" => "team-2", "execution.vm" => "agent-vm-7", "agent.session_id" => SESSION }
    [
      event(1, "2026-10-03T10:00:00Z", "created", "queued"),
      event(2, "2026-10-03T10:00:01Z", "queued", "queued"),
      event(3, "2026-10-03T10:01:00Z", "execution_started", "running", **started),
      event(4, "2026-10-03T10:05:00Z", "message_accepted", "running", actor: { kind: "person", id: "9", name: "Cy" },
        "message.text" => "Also fix the tax line"),
      event(5, "2026-10-03T10:30:00Z", "report", last_state, "execution.id" => "x1", "agent.session_id" => SESSION, "report.outcome" => "done",
        "report.summary" => "Fixed the total.", "report.checks" => report_checks,
        "report.artifacts" => [ "artifacts/cart.png", "artifacts/report.md" ]),
      event(6, "2026-10-03T10:31:30Z", "execution_ended", last_state, **started, "execution.reason" => "report",
        "execution.exit_code" => 0)
    ]
  end

  def stub_run(list = events, pr_url: "https://bitbucket.org/acme/shop/pull-requests/12", pr_outcome: "", closed: false, **kind)
    last = list.last[:attributes]
    run = { id: "run_1", seq: last["run.seq"], time: list.last[:time], kind: last["event.kind"], run_kind: "task", **kind, state: last["run.state"],
            reason: last["run.reason"], project: "shop", repository: "bitbucket.org/acme/shop", folder: "web",
            base_branch: "develop", trigger: "cli", title: "Fix the cart total", actor: { kind: "person", id: "7", name: "Ana" },
            pr: { url: pr_url, outcome: pr_outcome }, executions: 1,
            active: !closed, closed: closed }
    @run = run_after(run, list)
    stub_run_read(DISPATCHER, @run)
  end

  def stub_artifact(path, body, type)
    stub_request(:get, "#{EventStore.base_url}/api/#{@project.id}/agent-sessions/#{SESSION}/artifacts")
      .with(query: { path: path })
      .to_return(status: 200, headers: { "Content-Type" => type }, body: body)
  end

  def page
    get run_path(org_slug: "acme", id: "run_1"), headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }
    assert_response :success
    assert_equal "Runs/Show", response.parsed_body["component"]
    assert response.parsed_body.dig("props", "run", "run", "state").present?, "the page has no Run from the Dispatcher"
    response.parsed_body.dig("props", "run")
  end

  # The props that the page gives beside run, at once or deferred.
  def later_props
    props = response.parsed_body["props"].slice("run_memory", "run_board", "run_data_disk").compact.keys
    (props + Array(response.parsed_body.dig("deferredProps", "default"))).uniq.sort
  end

  def run_memory
    deferred("run_memory")
  end

  def deferred(prop)
    get run_path(org_slug: "acme", id: "run_1"), headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest,
      "X-Inertia-Partial-Component" => "Runs/Show", "X-Inertia-Partial-Data" => prop }
    assert_response :success
    response.parsed_body.dig("props", prop)
  end

  test "a member sees each field of the Run" do
    stub_run
    report = stub_artifact("artifacts/report.md", "# Report\n\nFixed the total.\n\nThe whole text.\n", "text/markdown; charset=utf-8")
    sign_in_as(@member)

    view = page

    run = view["run"]
    assert_equal [ "run_1", "done", "cli", "Fix the cart total", "shop", "bitbucket.org/acme/shop", "web", "develop" ],
      run.values_at("id", "state", "trigger", "title", "project", "repository", "folder", "base_branch")
    assert_equal "Ana", run.dig("actor", "name")
    assert_equal "https://bitbucket.org/acme/shop/pull-requests/12", run.dig("pr", "url")
    assert_equal({ "name" => "Shop", "slug" => "shop" }, view["project"])
    assert_equal [ 1, 2, 3, 4, 5, 6 ], view["events"].map { |e| e["seq"] }
    message = view["events"][3]
    assert_equal [ "message_accepted", "Also fix the tax line", true, "Cy" ],
      [ message["kind"], message["detail"], message["intervention"], message.dig("actor", "name") ]
    assert_equal false, view["events"][0]["intervention"]
    assert_equal "2026-10-03T10:00:00Z", view["events"][0]["time"]
    assert_equal [ SESSION ], view["agent_sessions"].map { |s| s["id"] }
    assert_equal agent_session_path(org_slug: "acme", id: SESSION), view["agent_sessions"].first["path"]
    assert_equal({ "message" => "solidtrace message run_1 \"<your message>\"", "take_over" => "solidtrace take-over run_1",
                   "hand_back" => "solidtrace hand-back run_1 \"<your message>\"",
                   "stop" => "solidtrace stop run_1" }, view["commands"])
    assert_requested report
  end

  test "a Run shows the model and the effort that the person selected, and empty ones with no choice" do
    stub_run([ event(1, "2026-10-03T10:00:00Z", "created", "queued", "run.model" => "sonnet", "run.effort" => "low") ])
    sign_in_as(@member)

    assert_equal [ "sonnet", "low" ], page["run"].values_at("model", "effort")

    stub_run([ event(1, "2026-10-03T10:00:00Z", "created", "queued") ])
    assert_equal [ "", "" ], page["run"].values_at("model", "effort")
  end

  test "each Execution shows its start, end, reason, account, VM and duration" do
    stub_run
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    sign_in_as(@member)

    execution = page["executions"].sole

    assert_equal [ "x1", "2026-10-03T10:01:00Z", "2026-10-03T10:31:30Z", "report", "team-2", "agent-vm-7", 1830, 0 ],
      execution.values_at("id", "start", "end", "reason", "account", "vm", "duration_seconds", "exit_code")
  end

  test "a taken-over Run shows its VM and the attach command, and the take-over's Execution is interactive" do
    attach = "docker exec -it -u engineer factory-local-agent-machine-1 sudo -u agent hc attach take-over"
    place = { "execution.vm" => "agent-machine-1", "execution.attach" => attach }
    list = events(last_state: "running").first(4) + [
      event(5, "2026-10-03T11:00:00Z", "execution_ended", "running", "execution.id" => "x1", "execution.vm" => "agent-machine-1",
        "execution.reason" => "taken over", "execution.exit_code" => 130),
      event(6, "2026-10-03T11:00:01Z", "take_over", "taken_over", actor: { kind: "person", id: "12", name: "Dee" },
        "execution.id" => "x2", "take_over.from_execution" => "x1", **place),
      event(7, "2026-10-03T11:00:02Z", "execution_started", "taken_over", actor: { kind: "person", id: "12", name: "Dee" },
        "execution.id" => "x2", "execution.form" => "interactive", "execution.account" => "team-2", **place)
    ]
    stub_run(list)
    sign_in_as(@member)

    view = page

    assert_equal({ "vm" => "agent-machine-1", "attach" => attach, "by" => { "kind" => "person", "id" => "12", "name" => "Dee" } },
      view["take_over"])
    assert_equal [ [ "x1", "headless", nil ], [ "x2", "interactive", attach ] ],
      view["executions"].map { |e| e.values_at("id", "form", "attach") }
  end

  test "a Run that a take-over queued shows the VM and the attach command of its take-over Execution" do
    attach = "docker exec -it -u engineer factory-local-agent-machine-2 sudo -u agent hc attach take-over"
    dee = { kind: "person", id: "12", name: "Dee" }
    list = events + [
      event(7, "2026-10-03T11:00:00Z", "take_over", "queued", actor: dee, "run.continued_from" => "done"),
      event(8, "2026-10-03T11:00:01Z", "queued", "queued", actor: { kind: "dispatcher", id: "", name: "Dispatcher" },
        "execution.id" => "x2"),
      event(9, "2026-10-03T11:01:00Z", "execution_started", "taken_over", actor: dee, "execution.id" => "x2",
        "execution.form" => "interactive", "execution.account" => "team-2", "execution.vm" => "agent-machine-2",
        "execution.attach" => attach)
    ]
    stub_run(list)
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    sign_in_as(@member)

    view = page

    assert_equal({ "vm" => "agent-machine-2", "attach" => attach, "by" => { "kind" => "person", "id" => "12", "name" => "Dee" } },
      view["take_over"])
  end

  test "after a second take-over the Run shows its person, its VM and its attach command, not those of the first one" do
    ben = { kind: "person", id: "8", name: "Ben" }
    ana = { kind: "person", id: "7", name: "Ana" }
    first = { "execution.id" => "x2", "execution.vm" => "agent-machine-1", "execution.attach" => "ssh agent-machine-1 -t hc attach take-over" }
    second = { "execution.id" => "x4", "execution.vm" => "agent-machine-2", "execution.attach" => "ssh agent-machine-2 -t hc attach take-over" }
    list = events(last_state: "running").first(4) + [
      event(5, "2026-10-03T10:40:00Z", "take_over", "taken_over", actor: ben, **first),
      event(6, "2026-10-03T10:40:05Z", "execution_started", "taken_over", actor: ben, "execution.form" => "interactive", **first),
      event(7, "2026-10-03T10:50:00Z", "execution_ended", "queued", actor: ben, "execution.reason" => "handed back", **first),
      event(8, "2026-10-03T10:51:00Z", "execution_started", "running", "execution.id" => "x3", "execution.vm" => "agent-machine-1"),
      event(9, "2026-10-03T11:00:00Z", "execution_ended", "running", "execution.id" => "x3", "execution.reason" => "taken over"),
      event(10, "2026-10-03T11:00:01Z", "take_over", "taken_over", actor: ana, **second),
      event(11, "2026-10-03T11:00:05Z", "execution_started", "taken_over", actor: ana, "execution.form" => "interactive", **second)
    ]
    stub_run(list)
    sign_in_as(@member)

    assert_equal({ "vm" => "agent-machine-2", "attach" => second["execution.attach"],
                   "by" => { "kind" => "person", "id" => "7", "name" => "Ana" } }, page["take_over"])
  end

  test "a Run that is not taken over has no take-over" do
    stub_run
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    sign_in_as(@member)

    view = page

    assert_nil view["take_over"]
    assert_nil view["environment"], "a task Run is not a dev environment"
  end

  test "a dev environment shows its attach command, VM, machine kind and start steps, and no take-over, report or hand-back" do
    attach = "ssh -t env-run_1 sudo -u agent hc attach shell"
    ana = { kind: "person", id: "7", name: "Ana" }
    list = [
      event(1, "2026-10-03T10:00:00Z", "created", "queued"),
      event(2, "2026-10-03T10:00:00Z", "queued", "queued"),
      event(3, "2026-10-03T10:00:00Z", "take_over", "queued", "run.started_interactive" => true),
      event(4, "2026-10-03T10:02:05Z", "execution_started", "taken_over", actor: ana, "execution.id" => "x1",
        "execution.form" => "interactive", "execution.vm" => "env-run_1", "execution.attach" => attach),
      event(5, "2026-10-03T10:02:20Z", "start_step", "taken_over", "execution.id" => "x1", "step.name" => "cloned"),
      event(6, "2026-10-03T10:02:21Z", "start_step", "taken_over", "execution.id" => "x1", "step.name" => "setup returned"),
      event(7, "2026-10-03T10:02:22Z", "start_step", "taken_over", "execution.id" => "x1", "step.name" => "shell ready")
    ]
    stub_run(list, pr_url: "", run_kind: "environment", machine_kind: "dev-us-east1", vm: "env-run_1")
    sign_in_as(@member)

    view = page

    assert_equal [ "environment", "dev-us-east1", "env-run_1", "develop" ],
      view["run"].values_at("run_kind", "machine_kind", "vm", "base_branch")
    assert_equal [ attach, true ], view["environment"].values_at("attach", "ready")
    assert_equal [ [ "queued", nil ], [ "VM ready", 125 ], [ "cloned", 15 ], [ "setup returned", 1 ], [ "shell ready", 1 ] ],
      view.dig("environment", "start_steps").map { |s| s.values_at("name", "seconds") }
    assert_nil view["take_over"], "the dev environment's section has the attach command"
    assert_nil view["report"]
    assert_equal({ "stop" => "solidtrace stop run_1", "environments" => "solidtrace env list" }, view["commands"])
  end

  test "a stopped dev environment whose Execution still runs has no attach commands and is not ready" do
    place = { "execution.id" => "x1", "execution.vm" => "env-run_1", "execution.attach" => "ssh env-run_1 -t hc attach shell",
              "execution.shell" => "ssh env-run_1 -t sudo -n -iu agent", "execution.root_shell" => "ssh env-run_1 -t sudo -n -i",
              "execution.herdr_via" => "ssh env-run_1 -T hc connect" }
    stub_run([
      event(1, "2026-10-03T10:00:00Z", "created", "queued"),
      event(2, "2026-10-03T10:02:05Z", "execution_started", "taken_over", "execution.form" => "interactive", **place),
      event(3, "2026-10-03T10:02:22Z", "start_step", "taken_over", "execution.id" => "x1", "step.name" => "shell ready"),
      event(4, "2026-10-03T11:00:00Z", "stop", "stopped")
    ], pr_url: "", run_kind: "environment", machine_kind: "dev-us-east1", vm: "env-run_1")
    sign_in_as(@member)

    view = page

    assert_nil view["executions"].sole["end"], "the Execution still runs"
    assert_equal [ nil, nil, nil, nil ], view["environment"].values_at("attach", "shell", "root_shell", "herdr_via")
    assert_not view.dig("environment", "ready")
  end

  test "a dev environment shows its data disk from the Dispatcher after the page: the Run that made it, new or reused, used, next, and its delete time while it is free" do
    stub_run([ event(1, "2026-10-03T10:00:00Z", "created", "queued"), event(2, "2026-10-03T11:00:00Z", "stop", "stopped") ],
      pr_url: "", run_kind: "environment", machine_kind: "dev-us-east1", vm: "env-run_1")
    dispatcher = ->(disk) { stub_run_read(DISPATCHER, @run.merge("data_disk" => disk).compact) }
    sign_in_as(@member)

    assert_not page["environment"].key?("disks")
    assert_equal [ "run_data_disk" ], later_props, "an environment has no Factory memory"

    dispatcher.call({ name: "data-run_0", run: "run_0", new: false, used: true, next: true, deletes_at: "2026-11-02T11:00:00Z" })
    assert_equal({ "disk" => { "name" => "data-run_0", "run" => "run_0", "new" => false, "used" => true, "next" => true,
                               "deletes_at" => "2026-11-02T11:00:00Z", "deleted_at" => nil }, "error" => nil }, deferred("run_data_disk"))

    dispatcher.call({ name: "data-run_1", run: "run_1", new: true, deletes_at: "2026-10-03T11:00:00Z" })
    assert_equal [ false, false ], deferred("run_data_disk")["disk"].values_at("used", "next"),
      "a disk that no VM used, and that the next dev environment does not get"

    dispatcher.call({ name: "data-run_1", run: "run_1", new: true })
    assert_equal [ "data-run_1", true, nil, nil ], deferred("run_data_disk")["disk"].values_at("name", "new", "deletes_at", "deleted_at"),
      "a VM has the disk: no delete time"

    dispatcher.call({ name: "data-run_1", run: "run_1", new: true, deleted_at: "2026-11-02T11:01:00Z" })
    assert_equal "2026-11-02T11:01:00Z", deferred("run_data_disk").dig("disk", "deleted_at")

    dispatcher.call(nil)
    assert_equal({ "disk" => nil, "error" => nil }, deferred("run_data_disk"), "no VM create yet")

    stub_request(:get, run_read(DISPATCHER, "run_1")).to_timeout
    answer = deferred("run_data_disk")
    assert_nil answer["disk"]
    assert_match "did not answer in time", answer["error"]
  end

  test "an Execution that has not ended has no end and no duration" do
    stub_run(events.first(3))
    sign_in_as(@member)

    execution = page["executions"].sole

    assert_equal [ "x1", "2026-10-03T10:01:00Z", nil, nil ], execution.values_at("id", "start", "end", "duration_seconds")
  end

  test "each intervention shows with its actor" do
    list = events + [ event(7, "2026-10-03T11:00:00Z", "stop", "stopped", actor: { kind: "person", id: "12", name: "Dee" }),
                      event(8, "2026-10-03T11:01:00Z", "take_over", "taken_over", actor: { kind: "person", id: "7", name: "Ana" }) ]
    stub_run(list)
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    sign_in_as(@member)

    interventions = page["interventions"]

    assert_equal [ [ "message_accepted", "Cy" ], [ "stop", "Dee" ], [ "take_over", "Ana" ] ],
      interventions.map { |e| [ e["kind"], e.dig("actor", "name") ] }
  end

  test "the take-over of an interactive start is an event but not an intervention, and a later take-over is one" do
    ana = { kind: "person", id: "7", name: "Ana" }
    list = [
      event(1, "2026-10-03T10:00:00Z", "created", "queued", actor: ana),
      event(2, "2026-10-03T10:00:01Z", "take_over", "queued", actor: ana, "run.started_interactive" => true),
      event(3, "2026-10-03T11:00:00Z", "take_over", "queued", actor: ana, "run.continued_from" => "waiting_on_person")
    ]
    stub_run(list)
    sign_in_as(@member)

    view = page

    assert_equal [ [ "take_over", false ], [ "take_over", true ] ],
      view["events"].last(2).map { |e| [ e["kind"], e["intervention"] ] }
    assert_equal [ 3 ], view["interventions"].map { |e| e["seq"] }
  end

  test "an account switch by the Dispatcher is an event but not an intervention, and shows the old and the new account" do
    dispatcher = { kind: "dispatcher", id: "", name: "Dispatcher" }
    list = events + [
      event(7, "2026-10-03T11:00:00Z", "account_switched", "queued", actor: dispatcher,
        "account.old" => "team-2", "account.new" => "team-3"),
      event(8, "2026-10-03T11:05:00Z", "account_switched", "queued", actor: { kind: "person", id: "12", name: "Dee" },
        "account.old" => "team-3", "account.new" => "team-4")
    ]
    stub_run(list)
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    sign_in_as(@member)

    view = page

    assert_equal [ [ "account_switched", "Dispatcher", false, "team-2 to team-3" ], [ "account_switched", "Dee", true, "team-3 to team-4" ] ],
      view["events"].last(2).map { |e| [ e["kind"], e.dig("actor", "name"), e["intervention"], e["detail"] ] }
    assert_equal [ "message_accepted", "account_switched" ], view["interventions"].map { |e| e["kind"] }
    assert_equal "Dee", view["interventions"].last.dig("actor", "name")
  end

  test "a Run whose Execution sent Run Logs links to them in the Logs explorer, and shows its logs events with their details" do
    logs = create(:project, organization: @organization, name: "Run logs", slug: "run-logs")
    started = { "execution.id" => "x1", "logs.project" => "run-logs" }
    list = [
      event(1, "2026-10-03T10:00:00Z", "created", "queued"),
      event(2, "2026-10-03T10:01:00Z", "execution_started", "running", **started),
      event(3, "2026-10-03T10:01:05Z", "logs_started", "running", "execution.id" => "x1"),
      event(4, "2026-10-03T10:20:00Z", "logs_not_sent", "running", "execution.id" => "x1", "logs.reason" => "Vector exited: 401"),
      event(5, "2026-10-03T10:31:00Z", "logs_stopped", "running", "execution.id" => "x1", "logs.drain_seconds" => 1.25),
      event(6, "2026-10-03T10:31:30Z", "execution_ended", "failed", "execution.id" => "x1", "execution.reason" => "exit")
    ]
    stub_run(list)
    sign_in_as(@member)

    view = page

    assert_equal({ "project" => "run-logs",
                   "path" => project_logs_path(logs, org_slug: "acme", from: "2026-10-03T10:00:00.000Z", to: "2026-10-03T10:32:30.000Z",
                     mode: "query", q: 'where run_id == "run_1"') }, view["logs"])
    assert_equal [ [ "logs_started", nil ], [ "logs_not_sent", "Vector exited: 401" ], [ "logs_stopped", "Vector stopped after 1.3 s" ] ],
      view["events"][2..4].map { |e| e.values_at("kind", "detail") }
  end

  test "a plugins event shows the plugins that the Run loaded and the ones that failed, with each reason" do
    stub_run([
      event(1, "2026-10-03T10:00:00Z", "created", "queued"),
      event(2, "2026-10-03T10:01:00Z", "plugins", "running", "execution.id" => "x1", "plugins.loaded" => "hello@team"),
      event(3, "2026-10-03T10:02:00Z", "plugins", "running", "execution.id" => "x2", "plugins.loaded" => "hello@team",
        "plugins.failed" => "nope@team: not found")
    ])
    sign_in_as(@member)

    assert_equal [ "loaded hello@team", "loaded hello@team; failed nope@team: not found" ],
      page["events"][1..2].map { |e| e["detail"] }
  end

  test "a harness_loaded event shows the model, the effort, the plugins with their versions, the skills and the agents" do
    stub_run([
      event(1, "2026-10-03T10:00:00Z", "created", "queued"),
      event(2, "2026-10-03T10:01:00Z", "harness_loaded", "running", "execution.id" => "x1", "harness.model" => "claude-opus-5-5",
        "harness.effort" => "xhigh", "harness.plugins" => "pstack 0.15.51, solidtrace 0.33.0",
        "harness.skills" => "solidtrace:autobuild, pstack:setup-pstack", "harness.agents" => "general-purpose, pstack:poteto-agent"),
      event(3, "2026-10-03T10:02:00Z", "harness_loaded", "running", "execution.id" => "x2", "harness.model" => "claude-sonnet-5-5",
        "harness.effort" => "")
    ])
    sign_in_as(@member)

    assert_equal [ "model claude-opus-5-5, effort xhigh; plugins pstack 0.15.51, solidtrace 0.33.0; " \
                   "skills solidtrace:autobuild, pstack:setup-pstack; agents general-purpose, pstack:poteto-agent",
                   "model claude-sonnet-5-5, effort not given by the factory" ],
      page["events"][1..2].map { |e| e["detail"] }
  end

  test "a logs_stopped event with a reason shows the reason, after the drain time when it has one" do
    list = [
      event(1, "2026-10-03T10:01:00Z", "execution_started", "running", "execution.id" => "x1", "logs.project" => "run-logs"),
      event(2, "2026-10-03T10:31:00Z", "logs_stopped", "running", "execution.id" => "x1", "logs.drain_seconds" => 10.04,
        "logs.reason" => "Vector did not stop in 10 s"),
      event(3, "2026-10-03T10:32:00Z", "logs_stopped", "running", "execution.id" => "x2", "logs.reason" => "Vector exited: 78")
    ]
    stub_run(list)
    sign_in_as(@member)

    assert_equal [ "Vector stopped after 10.0 s: Vector did not stop in 10 s", "Vector exited: 78" ],
      page["events"][1..2].map { |e| e["detail"] }
  end

  test "a Run with no Run Logs has no Logs link, and a Logs Project outside the Organization gives no path" do
    stub_run
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    sign_in_as(@member)
    assert_nil page["logs"]

    create(:project, organization: create(:organization, slug: "theirs"), slug: "run-logs")
    stub_run([ event(1, "2026-10-03T10:01:00Z", "execution_started", "running", "execution.id" => "x1", "logs.project" => "run-logs") ])
    assert_equal({ "project" => "run-logs", "path" => nil }, page["logs"])
  end

  test "an interrupt shows the text of its message, and an interrupt with no message has no detail" do
    list = events + [
      event(7, "2026-10-03T11:00:00Z", "interrupt", "running", "execution.id" => "x1", "message.id" => "m1",
        "message.text" => "Stop and use the other branch"),
      event(8, "2026-10-03T11:01:00Z", "interrupt", "running", "execution.id" => "x1")
    ]
    stub_run(list)
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    sign_in_as(@member)

    interrupts = page["interventions"].select { |e| e["kind"] == "interrupt" }

    assert_equal [ "Stop and use the other branch", nil ], interrupts.map { |e| e["detail"] }
  end

  test "an Execution of a lost machine has its end, and the lost machine as its reason, and is not live" do
    lost = event(4, "2026-10-03T10:20:00Z", "machine_lost", "queued", actor: { kind: "dispatcher", id: "", name: "Dispatcher" },
      "execution.id" => "x1", "machine_lost.reason" => "machine lost", "machine_lost.restart" => true)
    stub_run(events.first(3) + [ lost ])
    sign_in_as(@member)

    execution = page["executions"].sole

    assert_equal [ "x1", "2026-10-03T10:20:00Z", 1140, "the machine was lost", false ], execution.values_at("id", "end", "duration_seconds", "reason", "live")
  end

  test "an Execution that is running is live" do
    stub_run(events.first(3))
    sign_in_as(@member)

    assert_equal true, page["executions"].sole["live"]
  end

  test "the last report shows its checks with pass or fail and the output tail, its Artifacts, and artifacts/report.md in full" do
    stub_run
    text = "# Report\n\n#{"A long line of the summary. " * 400}\n\n## Cause report\n\nThe cart rounded each line.\n"
    stub_artifact("artifacts/report.md", text, "text/markdown; charset=utf-8")
    sign_in_as(@member)

    report = page["report"]

    assert_equal [ [ "unit", true, "12 pass" ], [ "lint", false, "1 error" ] ],
      report["checks"].map { |c| c.values_at("name", "passed", "output_tail") }
    assert_equal [ "bun lint", 1 ], report["checks"].last.values_at("command", "exit_status")
    assert_equal "Fixed the total.", report["summary"]
    image, markdown = report["artifacts"]
    assert_equal [ "artifacts/cart.png", true ], image.values_at("path", "image")
    assert_equal run_artifacts_path(org_slug: "acme", id: "run_1", path: "artifacts/cart.png"), image["url"]
    assert_equal [ "artifacts/report.md", false ], markdown.values_at("path", "image")
    assert_equal text, report["report_md"]
    assert_equal false, report["no_artifacts"]
  end

  test "a done report with no check that passed shows 'no artifacts'" do
    failed = checks.map { |c| c.merge(exit_status: 2, passed: false) }
    stub_run(events(report_checks: failed))
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    sign_in_as(@member)

    assert_equal true, page.dig("report", "no_artifacts")
  end

  test "a check with no exit status has not passed, so a done report with only that check shows 'no artifacts'" do
    stub_run(events(report_checks: [ { name: "unit", command: "bun test", started_at: "2026-10-03T10:20:00Z", output: "" } ]))
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    sign_in_as(@member)

    report = page["report"]

    assert_equal [ nil, false ], report["checks"].sole.values_at("exit_status", "passed")
    assert_equal true, report["no_artifacts"]
  end

  test "the Run's Project is the Project of its own Organization with that slug, never another Organization's" do
    stub_run
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    @organization.projects.find_by!(slug: "shop").update!(slug: "store")
    create(:project, organization: create(:organization, slug: "other"), name: "Other Shop", slug: "shop")
    sign_in_as(@member)

    assert_nil page["project"]
  end

  test "a report whose artifacts/report.md is not uploaded yet says so, and the rest of the page shows" do
    stub_run
    stub_request(:get, "#{EventStore.base_url}/api/#{@project.id}/agent-sessions/#{SESSION}/artifacts")
      .with(query: { path: "artifacts/report.md" }).to_return(status: 404, body: { error: "no such file" }.to_json)
    sign_in_as(@member)

    report = page["report"]

    assert_nil report["report_md"]
    assert_match "not uploaded", report["report_md_error"]
  end

  test "an Issue Run's report with a cause report and no PR shows the cause report, and is not 'no artifacts'" do
    list = events(report_checks: [])
    list[4][:attributes]["report.cause_report"] = "The cart rounded each line."
    stub_run(list, pr_url: "")
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    sign_in_as(@member)

    report = page["report"]

    assert_equal "The cart rounded each line.", report["cause_report"]
    assert_equal false, report["no_artifacts"]
  end

  test "an Issue Run's report with a cause report, a PR and no check that passed is 'no artifacts'" do
    list = events(report_checks: checks(lint_status: 1).map { |c| c.merge(exit_status: 1, passed: false) })
    list[4][:attributes]["report.cause_report"] = "The cart rounded each line."
    stub_run(list)
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    sign_in_as(@member)

    report = page["report"]

    assert_equal "The cart rounded each line.", report["cause_report"]
    assert_equal true, report["no_artifacts"]
  end

  test "an Artifact of the report shows: an image inline with its type, another file as a download" do
    stub_run
    stub_artifact("artifacts/cart.png", "\x89PNG the image".b, "image/png")
    stub_artifact("artifacts/report.md", "# Report", "text/markdown; charset=utf-8")
    sign_in_as(@member)

    get run_artifacts_path(org_slug: "acme", id: "run_1", path: "artifacts/cart.png")

    assert_response :success
    assert_equal "image/png", response.media_type
    assert_equal "\x89PNG the image".b, response.body.b
    assert_match "inline", response.headers["Content-Disposition"]
    assert_equal "nosniff", response.headers["X-Content-Type-Options"]

    get run_artifacts_path(org_slug: "acme", id: "run_1", path: "artifacts/report.md")

    assert_response :success
    assert_match "attachment", response.headers["Content-Disposition"]
    assert_equal "application/octet-stream", response.media_type
  end

  test "an Inertia visit to an Artifact of the report opens it as a full page" do
    sign_in_as(@member)

    get run_artifacts_path(org_slug: "acme", id: "run_1", path: "artifacts/cart.png"), headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }

    assert_response :conflict
    assert_equal run_artifacts_url(org_slug: "acme", id: "run_1", path: "artifacts/cart.png"), response.headers["X-Inertia-Location"]
  end

  test "each Organization with an Agent Project reads the Runs of its own, never another Organization's" do
    other = create(:organization, slug: "other")
    other_admin = create(:user)
    create(:organization_user, organization: other, user: other_admin, role: :admin)
    AgentSessionsSettings.turn_on(organization: other, user: other_admin,
      entries: [ "github.com/other/app" ], confirmed: "1")
    other.update!(dispatcher_url: "http://10.100.0.4:7610")
    own = stub_run
    stub_run_read(other.dispatcher_url, @run.deep_merge("detail" => { "row" => { "state" => "running" }, "reports" => [] }, "state" => "running"))
    sign_in_as(other_admin)

    get run_path(org_slug: "other", id: "run_1"), headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }

    assert_response :success
    assert_equal "running", response.parsed_body.dig("props", "run", "run", "state")
    assert_run_reads other.dispatcher_url, "run_1", [ { "detail" => "1" } ], user: other_admin, organization: other
    assert_not_requested own
  end

  test "a file that no report of the Run names is 404, and EventStore is not asked" do
    stub_run
    sign_in_as(@member)

    get run_artifacts_path(org_slug: "acme", id: "run_1", path: "artifacts/other.png")

    assert_response :not_found
    assert_not_requested :get, %r{/artifacts}
  end

  test "a Run that the Dispatcher does not have is 404" do
    stub_no_run(DISPATCHER, "run_2")
    sign_in_as(@member)

    get run_path(org_slug: "acme", id: "run_2")

    assert_response :not_found
  end

  test "the Stop button shows on a Run that can stop" do
    stub_run(events.first(4))
    sign_in_as(@member)

    assert_equal true, page.dig("stop", "can")
    assert_equal stop_run_path(org_slug: "acme", id: "run_1"), page.dig("stop", "path")
  end

  test "a Run that is done cannot stop" do
    stub_run
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    sign_in_as(@member)

    assert_equal false, page.dig("stop", "can")
  end

  test "a closed Run cannot stop, also when its last state is running" do
    stub_run(events.first(4), pr_outcome: "declined", closed: true)
    sign_in_as(@member)

    assert_equal "running", page.dig("run", "state")
    assert_equal false, page.dig("stop", "can")
  end

  test "the Stop button sends a stop with a factory token for the signed-in user" do
    stub_run(events.first(4))
    stop = stub_request(:post, "#{DISPATCHER}/api/v1/runs/run_1/stop")
      .to_return(status: 200, headers: { "Content-Type" => "application/json" }, body: { id: "run_1", state: "stopped" }.to_json)
    sign_in_as(@member)

    post stop_run_path(org_slug: "acme", id: "run_1")

    assert_redirected_to run_path(org_slug: "acme", id: "run_1")
    assert_requested(:post, "#{DISPATCHER}/api/v1/runs/run_1/stop") do |request|
      token = Oauth::ConsoleToken.find_live(request.headers["Authorization"].to_s.delete_prefix("Bearer "))
      token && token.user == @member && token.organization == @organization
    end
    assert_requested stop
  end

  test "a stop that the Dispatcher refuses shows its error" do
    stub_request(:post, "#{DISPATCHER}/api/v1/runs/run_1/stop")
      .to_return(status: 409, headers: { "Content-Type" => "application/json" }, body: { error: "the Run is closed" }.to_json)
    sign_in_as(@member)

    post stop_run_path(org_slug: "acme", id: "run_1")

    assert_redirected_to run_path(org_slug: "acme", id: "run_1")
    assert_equal "The Dispatcher did not stop the Run: the Run is closed", flash[:alert]
  end

  test "a stop with no Dispatcher URL is 404 and calls nothing" do
    @organization.update!(dispatcher_url: nil)
    sign_in_as(@member)

    post stop_run_path(org_slug: "acme", id: "run_1")

    assert_response :not_found
  end

  test "the Memory list has each version of the Factory memory that the Run wrote, with a link to that version" do
    stub_run
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    writer = { kind: "run", run_id: "run_1", execution_id: "x1" }
    stub_dispatcher_run({ memory: [
        { project: "shop", name: "db notes.md", version: 1, hash: "h1", written_at: "2026-10-03T10:20:00Z", writer: writer, base_version: 0 },
        { project: "shop", name: "old.md", version: 3, deleted: true, hash: "", written_at: "2026-10-03T10:21:00Z", writer: writer, base_version: 2 }
      ] })
    sign_in_as(@member)

    memory = run_memory

    assert_nil memory["error"]
    assert_equal [ [ "db notes.md", 1, nil ], [ "old.md", 3, true ] ], memory["versions"].map { |v| v.values_at("name", "version", "deleted") }
    assert_equal [ "/acme/factory_memory/shop/db%20notes.md?version=1", "/acme/factory_memory/shop/old.md?version=3" ],
      memory["versions"].map { |v| v["path"] }
  end

  test "the Memory list is empty for a Run that wrote none, and says why when the Dispatcher fails" do
    stub_run
    sign_in_as(@member)

    assert_equal({ "versions" => [], "error" => nil }, run_memory)

    stub_request(:get, run_read(DISPATCHER, "run_1")).to_timeout
    memory = run_memory
    assert_equal [], memory["versions"]
    assert_match "did not answer in time", memory["error"]
  end

  test "the Memory list says why when the Dispatcher refuses the Run with a status other than 404" do
    stub_run
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    sign_in_as(@member)

    { 403 => "the person is not a member of acme", 500 => "database is locked" }.each do |status, error|
      stub_request(:get, run_read(DISPATCHER, "run_1"))
        .to_return(status: status, headers: { "Content-Type" => "application/json" }, body: { error: error }.to_json)

      assert_equal({ "versions" => [], "error" => error.upcase_first }, run_memory)
    end
  end

  def board_run(**fields)
    agent = { kind: "agent", id: "ex_9" }
    { id: "run_1", memory: [], stage: "build", head_commit: HEAD, active: true,
      tickets: [
        { id: "T1", title: "Dispatcher", stage: "review", fail_count: 1, contract_commits: [ "9abcdef" ],
          test_commands: [ "go test ./dispatcher/" ], created_at: "2026-10-03T10:00:00Z", updated_at: "2026-10-03T10:20:00Z",
          last_check: { name: "", command: "go test ./dispatcher/", exit_status: 0, passed: true, started_at: "2026-10-03T10:19:00Z",
                        duration_ms: 1200, output: "", head_commit: HEAD, clean: true } },
        { id: "T2", title: "Console", stage: "contract", fail_count: 0, contract_commits: [], test_commands: [],
          created_at: "2026-10-03T10:00:01Z", updated_at: "2026-10-03T10:00:01Z" }
      ],
      not_applied: [
        { event: "criteria", from: "build", to: "criteria", applied: false, actor: agent, at: "2026-10-03T10:05:00Z",
          reason: "the Run stage is build: it does not move back to criteria" },
        { ticket: "T2", event: "guard", from: "contract", to: "", applied: false, actor: agent, at: "2026-10-03T10:06:00Z",
          reason: "T2: guard is not legal in contract" },
        { ticket: "T9", event: "red", from: "", to: "", applied: false, actor: agent, at: "2026-10-03T10:07:00Z",
          reason: "no ticket T9: add it first" }
      ],
      would_refuse: [
        { execution_id: "ex_9", head_commit: HEAD, open_tickets: [ { id: "T1", stage: "review" }, { id: "T2", stage: "contract" } ],
          no_check_passed: false, refuses: true, at: "2026-10-03T10:21:00Z" }
      ] }.merge(fields)
  end

  # The Run of the last stub_run, with more fields.
  def stub_dispatcher_run(fields)
    stub_run_read(DISPATCHER, @run.merge(fields.stringify_keys))
  end

  test "a task Run's board comes from the Dispatcher: the Run stage, each ticket with its last check and its changes that were not applied, and the would-refuse rows" do
    stub_run
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    stub_dispatcher_run(board_run)
    sign_in_as(@member)

    page
    assert_includes later_props, "run_board"

    answer = deferred("run_board")
    assert_nil answer["error"]
    board = answer["board"]
    assert_equal [ true, "build", HEAD ], board.values_at("active", "stage", "head_commit")
    assert_equal %w[T1 T2], board["tickets"].map { |t| t["id"] }
    first, second = board["tickets"]
    assert_equal [ "Dispatcher", "review", 1, [ "9abcdef" ], [ "go test ./dispatcher/" ] ],
      first.values_at("title", "stage", "fail_count", "contract_commits", "test_commands")
    assert_equal [ "go test ./dispatcher/", true, 0, HEAD, true ],
      first["last_check"].values_at("command", "passed", "exit_status", "head_commit", "clean")
    assert_equal [], first["not_applied"]
    assert_equal [ "Console", "contract", 0 ], second.values_at("title", "stage", "fail_count")
    assert_nil second["last_check"]
    assert_equal [ [ "guard", "contract", "", "T2: guard is not legal in contract", "2026-10-03T10:06:00Z" ] ],
      second["not_applied"].map { |c| c.values_at("event", "from", "to", "reason", "at") }
    assert_equal({ "kind" => "agent", "id" => "ex_9" }, second.dig("not_applied", 0, "actor").slice("kind", "id"))
    assert_equal [ "the Run stage is build: it does not move back to criteria", "no ticket T9: add it first" ],
      board["not_applied"].map { |c| c["reason"] }, "the Run stage's rows and the rows of a ticket that does not exist"
    assert_equal [ [ "ex_9", HEAD, [ { "id" => "T1", "stage" => "review" }, { "id" => "T2", "stage" => "contract" } ], false, true ] ],
      board["would_refuse"].map { |r| r.values_at("execution_id", "head_commit", "open_tickets", "no_check_passed", "refuses") }
  end

  test "the board gives each row of the PR gate with what is missing and if the gate refused the call, also for a Run with no tickets" do
    stub_run
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    no_head = { item: "no_head", text: "the pr call has no head commit", repair: "bake the agent VM image again" }
    no_check = { item: "no_check", text: "no clean check passed at commit #{HEAD}", repair: "run solidtrace check COMMAND" }
    row = { execution_id: "ex_9", head_commit: HEAD, open_tickets: [], no_check_passed: true, at: "2026-10-03T10:21:00Z" }
    stub_dispatcher_run({ active: true, would_refuse: [
      row.merge(head_commit: "", missing: [ no_head ], refuses: true, refused: true),
      row.merge(missing: [ no_check ], refuses: true, refused: false),
      row.merge(no_check_passed: false, missing: [], refuses: false, refused: false)
    ] })
    sign_in_as(@member)

    board = deferred("run_board")["board"]

    assert_equal [], board["tickets"]
    assert_equal [ [ "", [ no_head.stringify_keys ], true, true ], [ HEAD, [ no_check.stringify_keys ], true, false ], [ HEAD, [], false, false ] ],
      board["would_refuse"].map { |r| r.values_at("head_commit", "missing", "refuses", "refused") }
  end

  test "the board of a Run with no tickets has none and says whether the Run is active, and is null with the error when the Dispatcher does not answer" do
    stub_run
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    sign_in_as(@member)

    stub_dispatcher_run({ active: true })
    answer = deferred("run_board")
    assert_nil answer["error"]
    assert_equal [ true, [] ], answer["board"].values_at("active", "tickets"), "an active Run with no tickets yet"

    stub_request(:get, run_read(DISPATCHER, "run_1")).to_timeout
    silent = deferred("run_board")
    assert_nil silent["board"]
    assert_match "did not answer in time", silent["error"]
  end

  test "the page of a dev environment has no board, and the page is 404 with the Factory off" do
    stub_run([ event(1, "2026-10-03T10:00:00Z", "created", "queued"), event(2, "2026-10-03T11:00:00Z", "stop", "stopped") ],
      pr_url: "", run_kind: "environment", machine_kind: "dev-us-east1", vm: "env-run_1")
    sign_in_as(@member)

    page
    assert_equal [ "run_data_disk" ], later_props

    @organization.update!(dispatcher_url: nil)
    get run_path(org_slug: "acme", id: "run_1")
    assert_response :not_found
  end

  test "the Factory memory and the board load from one read of the Dispatcher" do
    stub_run
    stub_artifact("artifacts/report.md", "Fixed.", "text/markdown")
    read = stub_dispatcher_run(board_run(memory: [
      { project: "shop", name: "db.md", version: 1, hash: "h1", written_at: "2026-10-03T10:20:00Z",
        writer: { kind: "run", run_id: "run_1", execution_id: "x1" }, base_version: 0 }
    ]))
    sign_in_as(@member)

    get run_path(org_slug: "acme", id: "run_1"), headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest,
      "X-Inertia-Partial-Component" => "Runs/Show", "X-Inertia-Partial-Data" => "run_memory,run_board" }
    assert_response :success

    props = response.parsed_body["props"]
    assert_equal [ "db.md" ], props.dig("run_memory", "versions").map { |v| v["name"] }
    assert_equal %w[T1 T2], Array(props.dig("run_board", "board", "tickets")).map { |t| t["id"] }
    assert_requested read, times: 1
  end

  test "a member who is not in the Organization gets 404 for the page, the Run artifacts and the stop" do
    sign_in_as(create(:user))

    get run_path(org_slug: "acme", id: "run_1")
    assert_response :not_found
    get run_artifacts_path(org_slug: "acme", id: "run_1", path: "artifacts/cart.png")
    assert_response :not_found
    post stop_run_path(org_slug: "acme", id: "run_1")
    assert_response :not_found

    assert_not_requested :any, %r{#{DISPATCHER}}
    assert_no_run_read_from_event_store
  end
end
