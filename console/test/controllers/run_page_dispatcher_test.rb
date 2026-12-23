# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

# The Run page with the Runs of cli/dispatcherapi/testdata/run-details.json.
class RunPageDispatcherTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper
  include RunDetailsHelper

  DISPATCHER = "http://10.100.0.3:8080"

  setup do
    @organization = create(:organization, slug: "acme", dispatcher_url: DISPATCHER)
    admin = create(:user, name: "Ada")
    create(:organization_user, organization: @organization, user: admin, role: :admin)
    @member = create(:user, name: "Bob")
    create(:organization_user, organization: @organization, user: @member, role: :member)
    create(:project, organization: @organization, name: "Shop", slug: "shop")
    @project = AgentSessionsSettings.turn_on(organization: @organization, user: admin,
      entries: [ "github.com/acme/shop" ], confirmed: "1").project
    travel_to Time.utc(2026, 12, 22, 12, 0, 0)
    stub_event_store_runs
    @files = stub_request(:get, %r{\A#{Regexp.escape(EventStore.base_url)}/api/#{@project.id}/agent-sessions/[^/]+/artifacts\?})
      .to_return(status: 200, headers: { "Content-Type" => "text/markdown" }, body: "# Report")
    sign_in_as(@member)
  end

  def open_page(id, partial: nil)
    headers = { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }
    headers.merge!("X-Inertia-Partial-Component" => "Runs/Show", "X-Inertia-Partial-Data" => partial) if partial
    get run_path(org_slug: "acme", id: id), headers: headers
    assert_response :success
    response.parsed_body["props"]
  end

  def page(run)
    stub_run_read(DISPATCHER, run)
    view = open_page(run["id"])["run"]
    assert_equal run["state"], view.dig("run", "state"), "the page has the Run's state from the Dispatcher"
    view
  end

  def artifact_url(session, path)
    "#{EventStore.base_url}/api/#{@project.id}/agent-sessions/#{session}/artifacts?#{{ path: path }.to_query}"
  end

  test "the page shows each field of the Run from the Dispatcher, and asks EventStore for no Run" do
    run = shared_run("task")

    view = page(run)

    fields = view["run"]
    assert_equal [ run["id"], "taken_over", "taken over by Ben", "task", "shop", "bitbucket.org/example/shop", "web", "main", "person", "Fix the cart total" ],
      fields.values_at("id", "state", "reason", "run_kind", "project", "repository", "folder", "base_branch", "trigger", "title")
    assert_equal [ { "kind" => "person", "id" => "7", "name" => "Ana" }, { "url" => "", "outcome" => "" }, 4, true, false ],
      fields.values_at("actor", "pr", "executions", "active", "closed")
    assert_equal [ "opus", "high", "2026-12-22T09:51:00.123456Z", false ], fields.values_at("model", "effort", "time", "time_estimated")
    assert_equal({ "name" => "Shop", "slug" => "shop" }, view["project"])
    assert_equal run["detail"]["sessions"].map { |id| { "id" => id, "path" => agent_session_path(org_slug: "acme", id: id) } }, view["agent_sessions"]
    assert_equal({ "vm" => "agent-4", "attach" => "ssh agent-4 -t sudo -u agent hc attach take-over",
                   "by" => { "kind" => "person", "id" => "8", "name" => "Ben" } }, view["take_over"])
    assert_nil view["environment"]
    assert_equal true, view.dig("stop", "can")
    assert_equal [ "ok", 0 ], [ view.dig("dispatcher", "state"), view["events_missing"] ]
    assert_no_run_read_from_event_store
  end

  test "each Execution shows its times, reason, exit code, account, VM and form, and only the take-over is live" do
    executions = page(shared_run("task"))["executions"]

    assert_equal [
      [ "x1", "2026-12-22T09:01:00Z", "2026-12-22T09:11:00Z", 600, "reported", 0, "team-1", "agent-1", "headless", nil, false ],
      [ "x2", "2026-12-22T09:21:00Z", "2026-12-22T09:25:00Z", 240, "the machine was lost", nil, "team-1", "agent-2", "headless", nil, false ],
      [ "x3", "2026-12-22T09:26:00Z", "2026-12-22T09:46:00Z", 1200, "reported", 0, "team-2", "agent-3", "headless", nil, false ],
      [ "x4", "2026-12-22T09:51:00.123456Z", nil, nil, nil, nil, "team-2", "agent-4", "interactive", "ssh agent-4 -t sudo -u agent hc attach take-over", true ]
    ], executions.map { |e| e.values_at("id", "start", "end", "duration_seconds", "reason", "exit_code", "account", "vm", "form", "attach", "live") }
  end

  test "an Execution that the Dispatcher queued again shows its end and its reason, one that ended before its start shows, and one that waits for its start does not" do
    run = shared_run("task")
    run["executions"] = [
      { "id" => "q1", "state" => "ended", "dispatched_at" => "2026-12-22T09:00:01Z", "started_at" => "2026-12-22T09:01:00Z",
        "ended_at" => "2026-12-22T09:02:00Z", "end_reason" => "preempted", "form" => "headless", "account" => "team-1", "vm" => "agent-1" },
      { "id" => "q2", "state" => "ended", "dispatched_at" => "2026-12-22T09:03:00Z", "ended_at" => "2026-12-22T09:04:00Z", "machine_lost" => "machine lost",
        "form" => "headless" },
      { "id" => "q3", "state" => "dispatched", "dispatched_at" => "2026-12-22T09:05:00Z", "form" => "headless" }
    ]
    run.merge!("state" => "queued", "reason" => "preempted")
    run["detail"]["row"].merge!("state" => "queued", "reason" => "preempted")

    executions = page(run)["executions"]

    assert_equal [ [ "q1", "2026-12-22T09:01:00Z", "2026-12-22T09:02:00Z", 60, "preempted", false ],
                   [ "q2", nil, "2026-12-22T09:04:00Z", nil, "machine lost", false ] ],
      executions.map { |e| e.values_at("id", "start", "end", "duration_seconds", "reason", "live") }
  end

  test "an Execution with no end of a Closed Run is not live" do
    run = shared_run("task")
    run["detail"]["row"].merge!("active" => false, "closed" => true)

    assert_equal [ false ], page(run)["executions"].last(1).map { |e| e["live"] }
  end

  test "a Run that a person just took over shows who, the VM and the attach command before the take-over starts" do
    run = shared_run("task")
    run["executions"][2].except!("ended_at", "end_reason", "exit_code")["state"] = "running"
    run["executions"][3].except!("started_at", "ready_at")["state"] = "dispatched"

    assert_equal({ "vm" => "agent-4", "attach" => "ssh agent-4 -t sudo -u agent hc attach take-over",
                   "by" => { "kind" => "person", "id" => "8", "name" => "Ben" } }, page(run)["take_over"])
  end

  test "the page shows each run event with its details, and the interventions of people" do
    run = shared_run("task")

    view = page(run)

    assert_equal run["detail"]["events"].map { |e| e.values_at("run.seq", "time", "event.kind", "run.state") },
      view["events"].map { |e| e.values_at("seq", "time", "kind", "state") }
    details = view["events"].to_h { |e| [ e["seq"], e["detail"] ] }
    assert_equal [ "Also fix the tax line", "needs_a_person", "reported" ], details.values_at(4, 5, 6)
    assert_equal [ [ 4, "Cy" ], [ 7, "Ana" ], [ 14, "Ben" ] ], view["interventions"].map { |e| [ e["seq"], e.dig("actor", "name") ] }
    assert_equal "needs a person", view["events"][5]["reason"]
  end

  test "the page shows the last report with its time, its checks with their time and output, and its artifacts" do
    run = shared_run("task")
    first, second = run["detail"]["sessions"]

    report = page(run)["report"]

    assert_equal [ "2026-12-22T09:45:00Z", "done", "The newest price rule wins now.", nil, "# Report", nil ],
      report.values_at("time", "outcome", "summary", "question", "report_md", "report_md_error")
    assert_equal [ [ "test", "go test ./...", 0, true, "2026-12-22T09:41:00Z", "ok  \tshop/cart\t0.412s\n" ],
                   [ nil, "bin/lint", 2, false, "2026-12-22T09:42:00Z", "cart.go:12: unused variable\n" ] ],
      report["checks"].map { |c| c.values_at("name", "command", "exit_status", "passed", "time", "output_tail") }
    assert_equal [ [ "artifacts/cart.png", true ], [ "artifacts/report.md", false ] ], report["artifacts"].map { |a| a.values_at("path", "image") }
    assert_requested :get, artifact_url(second, "artifacts/report.md"), times: 1
    assert_not_requested :get, artifact_url(first, "artifacts/report.md")
  end

  test "an artifact comes from the Agent session of the newest report that names it, also of an earlier report" do
    run = shared_run("task")
    first, second = run["detail"]["sessions"]
    stub_run_read(DISPATCHER, run)

    { "artifacts/before.png" => first, "artifacts/cart.png" => second, "artifacts/report.md" => second }.each do |path, session|
      get run_artifacts_path(org_slug: "acme", id: run["id"], path: path)

      assert_response :success, path
      assert_requested :get, artifact_url(session, path), times: 1
    end
    get run_artifacts_path(org_slug: "acme", id: run["id"], path: "artifacts/other.png")
    assert_response :not_found
    assert_requested @files, times: 3
    assert_no_run_read_from_event_store
  end

  test "an artifact says why the Dispatcher does not answer, and is 404 with the Factory off" do
    stub_request(:get, run_read(DISPATCHER, "run_1")).to_timeout

    get run_artifacts_path(org_slug: "acme", id: "run_1", path: "artifacts/cart.png")
    assert_response :service_unavailable
    assert_match "The Dispatcher at #{DISPATCHER} did not answer in time", response.body

    @organization.update!(dispatcher_url: nil)
    get run_artifacts_path(org_slug: "acme", id: "run_1", path: "artifacts/cart.png")
    assert_response :not_found
  end

  test "a dev environment shows its commands, its start steps from its Executions and its data disk" do
    run = shared_run("environment")
    vm = "env-#{run["id"]}"

    view = page(run)

    environment = view["environment"]
    assert_equal [ "ssh #{vm} -t sudo -u agent hc attach shell", "ssh #{vm} -t sudo -n -iu agent", "ssh #{vm} -t sudo -n -i",
                   "ssh #{vm} -T sudo -n -u agent -H hc connect #", true ], environment.values_at("attach", "shell", "root_shell", "herdr_via", "ready")
    assert_equal [ [ "queued", "2026-12-22T08:00:00Z", nil ], [ "VM ready", "2026-12-22T08:01:30Z", 90 ], [ "cloned", "2026-12-22T08:01:40Z", 10 ],
                   [ "setup returned", "2026-12-22T08:01:43Z", 3 ], [ "shell ready", "2026-12-22T08:01:44Z", 1 ] ],
      environment["start_steps"].map { |s| s.values_at("name", "time", "seconds") }
    assert_equal [ "environment", "dev-us-east1", vm ], view["run"].values_at("run_kind", "machine_kind", "vm")
    assert_nil view["take_over"]
    assert_nil view["report"]
    assert_equal "data-#{run["id"]}", open_page(run["id"], partial: "run_data_disk").dig("run_data_disk", "disk", "name")
  end

  test "a Run from before the detail says what is not recorded" do
    run = shared_run("from_before")

    view = page(run)

    assert_equal [ 12, [], [] ], view.values_at("events_missing", "events", "interventions")
    assert_equal [ "sonnet", "low", true, true ], view["run"].values_at("model", "effort", "time_estimated", "closed")
    assert_equal run["detail"]["sessions"], view["agent_sessions"].pluck("id")
    assert_equal %w[o1 o2], view["executions"].pluck("id")
    report = view["report"]
    assert report.key?("time")
    assert_equal [ nil, "The page shows the date.", nil, "The Agent session of this report is not recorded, so artifacts/report.md cannot show." ],
      report.values_at("time", "summary", "report_md", "report_md_error")
    assert_not_requested @files
    get run_artifacts_path(org_slug: "acme", id: run["id"], path: "artifacts/report.md")
    assert_response :not_found
  end

  test "the page shows the Run when EventStore is down, and says only that artifacts/report.md cannot be read" do
    WebMock.reset!
    stub_request(:any, /\A#{Regexp.escape(EventStore.base_url)}/).to_timeout

    view = page(shared_run("task"))

    assert_equal [ 4, 15, 3, true ], [ view["executions"].size, view["events"].size, view["interventions"].size, view.dig("stop", "can") ]
    assert_equal "The newest price rule wins now.", view.dig("report", "summary")
    assert_nil view.dig("report", "report_md")
    assert_match "EventStore can't read artifacts/report.md", view.dig("report", "report_md_error")
  end

  test "the page, its memory and its board come from one read of the Dispatcher, and a read of the board alone asks for no detail" do
    run = shared_run("task")
    stub_run_read(DISPATCHER, run)

    props = open_page(run["id"])
    later = response.parsed_body.fetch("deferredProps", {}).values.flatten
    props = props.merge(open_page(run["id"], partial: later.join(","))) if later.any?

    assert_equal "taken_over", props.dig("run", "run", "state")
    assert_equal [ "prices.md" ], props.dig("run_memory", "versions").pluck("name")
    assert_equal %w[T1 T2], props.dig("run_board", "board", "tickets").pluck("id")
    assert_run_reads DISPATCHER, run["id"], [ { "detail" => "1" } ], user: @member, organization: @organization

    WebMock.reset_executed_requests!
    open_page(run["id"], partial: "run_board")

    assert_run_reads DISPATCHER, run["id"], [ {} ], user: @member, organization: @organization
  end

  test "a Run that the Dispatcher does not have is 404, also with an older Dispatcher, and so is each Run with the Factory off" do
    stub_no_run(DISPATCHER, "run_2")

    get run_path(org_slug: "acme", id: "run_2")
    assert_response :not_found
    assert_not_requested :get, "#{DISPATCHER}/api/v1/status"

    @organization.update!(dispatcher_url: nil)
    get run_path(org_slug: "acme", id: "run_2")
    assert_response :not_found
    assert_no_run_read_from_event_store
  end

  test "the page says why the Dispatcher gives no Run: no answer, a refusal, or an older Dispatcher" do
    notice = ->() do
      view = open_page("run_1")["run"]
      assert_equal [ "run_1", false ], [ view.dig("run", "id"), view.dig("stop", "can") ]
      view["dispatcher"]&.values_at("state", "title", "message")
    end
    stub_request(:get, run_read(DISPATCHER, "run_1")).to_timeout
    assert_equal [ "unreachable", "Kitchen is unreachable", "The Dispatcher at #{DISPATCHER} did not answer in time. Check that it runs and that Console " \
                   "can reach it at this URL." ], notice.call

    stub_request(:get, run_read(DISPATCHER, "run_1"))
      .to_return(status: 403, headers: JSON_TYPE, body: { error: "the person is not a member of acme" }.to_json)
    assert_equal [ "refused", "The Dispatcher refused the read", "The person is not a member of acme" ], notice.call

    stub_old_run_read(DISPATCHER, "run_1")
    assert_equal [ "upgrade", "The Dispatcher needs an upgrade",
                   "The Dispatcher at #{DISPATCHER} is v0.35.1. This page needs v0.36.0 or later." ], notice.call
    assert_no_run_read_from_event_store
  end
end
