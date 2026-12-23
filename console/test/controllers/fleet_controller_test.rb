# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class FleetControllerTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper
  include DispatcherRunsHelper

  DISPATCHER = "http://10.100.0.3:7600"
  STEP = { "agent_text" => "Reading <b>the cart</b>", "last_line_kind" => "assistant/text" }.freeze
  TASK_LIST = {
    "queued" => 1, "in_progress" => 1, "done" => 0, "dropped" => 0, "changed_at" => "2026-10-03T09:00:00Z", "last_done" => [],
    "current" => [ { "title" => "Fix <b>the cart</b>", "started_at" => "2026-10-03T09:00:00Z" } ],
  }.freeze

  DAY = { "from" => "2026-10-02T12:00:00.000Z", "to" => "2026-10-03T12:00:00.000Z" }.freeze

  setup do
    @organization = create(:organization, slug: "acme")
    @admin = create(:user, name: "Ada")
    create(:organization_user, organization: @organization, user: @admin, role: :admin)
    @member = create(:user, name: "Bob")
    create(:organization_user, organization: @organization, user: @member, role: :member)
    travel_to Time.utc(2026, 10, 3, 12, 0, 0)
    stub_event_store_runs
  end

  def turn_on(factory: true)
    @organization.update!(dispatcher_url: DISPATCHER) if factory
    AgentSessionsSettings.turn_on(organization: @organization, user: @admin, entries: [ "github.com/acme/shop" ], confirmed: "1").project
  end

  def run_row(id, state: "running", active: true, time: "2026-10-03T10:00:00Z", executions: 1, **more)
    dispatcher_row(id, state: state, active: active, last_event_at: time, execution_count: executions, title: "Run #{id}", **more)
  end

  def session_row(title, last: "2026-10-03T09:00:00Z", run_id: "", step: STEP, task_list: nil)
    {
      id: SecureRandom.uuid, title: title, first: "2026-10-03T08:00:00Z", last: last, user_id: run_id.empty? ? @member.id : 0,
      repository: "github.com/acme/shop", folder: "", run_id: run_id, project: run_id.empty? ? "" : "shop", current_step: step,
      task_list: task_list,
    }.compact
  end

  def answer(body)
    { status: 200, headers: { "Content-Type" => "application/json" }, body: body.to_json }
  end

  def stub_runs(*runs)
    stub_dispatcher_runs(DISPATCHER, runs: runs)
  end

  def stub_sessions(project, *sessions, more: false)
    stub_request(:post, "#{EventStore.base_url}/api/#{project.id}/agent-sessions")
      .with(body: hash_including(DAY)).to_return(answer(agent_sessions: sessions, more: more))
  end

  def page
    get fleet_path(org_slug: "acme"), headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }
    assert_response :success
    assert_equal "Fleet/Index", response.parsed_body["component"]
    response.parsed_body.dig("props", "fleet")
  end

  def titles(view)
    view["rows"].map { |row| row["title"] }
  end

  test "Runs that wait on a person come first with their question, then the latest activity" do
    project = turn_on
    stub_runs(run_row("working"), run_row("waits", state: "waiting_on_person", time: "2026-10-03T07:00:00Z", question: "Which rule wins?"),
      run_row("over", state: "done", active: false))
    stub_sessions(project, session_row("older", last: "2026-10-03T11:00:00Z"), session_row("newer", last: "2026-10-03T11:00:00.5Z"),
      session_row("of working", run_id: "working"), session_row("of waits", run_id: "waits", last: "2026-10-03T06:59:00Z"))
    sign_in_as(@member)

    view = page

    assert view.dig("event_store", "available")
    assert_equal false, view["more"]
    assert_equal [ "Run waits", "newer", "older", "Run working" ], titles(view)
    waits, newer = view["rows"]
    assert_equal [ "run", "waits", "waiting_on_person", "Which rule wins?", "bitbucket.org/example/shop", "web", "2026-10-03T07:00:00Z" ],
      waits.values_at("kind", "id", "state", "question", "repository", "folder", "last")
    assert_equal({ "id" => "waits", "project" => "shop" }, waits["run"])
    assert_equal STEP, waits["current_step"]
    assert_equal [ "agent_session", { "id" => @member.id, "name" => "Bob" }, nil ], newer.values_at("kind", "person", "run")
    assert_equal STEP, newer["current_step"]
  end

  test "an Agent session of an Active Run has no row of its own, and its latest one gives the Run's step and activity" do
    project = turn_on
    stub_runs(run_row("r1"), run_row("queued", state: "queued", executions: 0))
    stub_sessions(project, session_row("first", run_id: "r1", last: "2026-10-03T09:00:00Z", step: { agent_text: "old" }),
      session_row("second", run_id: "r1", last: "2026-10-03T11:30:00Z"), session_row("of a Run that ended", run_id: "r0"))
    sign_in_as(@member)

    view = page

    assert_equal [ "Run r1", "Run queued", "of a Run that ended" ], titles(view)
    assert_equal [ STEP, "2026-10-03T11:30:00Z" ], view["rows"].first.values_at("current_step", "last")
    assert_equal({ "id" => "r0", "project" => "shop" }, view["rows"].last["run"])
  end

  test "a row has the Agent tasks of its Agent session, and a Run's row those of the Agent session that gives its step" do
    project = turn_on
    stub_runs(run_row("r1"), run_row("r2"))
    stub_sessions(project, session_row("with a list", last: "2026-10-03T11:50:00Z", task_list: TASK_LIST), session_row("with none", last: "2026-10-03T11:40:00Z"),
      session_row("first", run_id: "r1", last: "2026-10-03T11:20:00Z", task_list: TASK_LIST.merge("queued" => 9)),
      session_row("second", run_id: "r1", last: "2026-10-03T11:30:00Z", task_list: TASK_LIST),
      session_row("first", run_id: "r2", last: "2026-10-03T11:00:00Z", task_list: TASK_LIST), session_row("second", run_id: "r2", last: "2026-10-03T11:10:00Z"))
    sign_in_as(@member)

    assert_equal [ [ "with a list", TASK_LIST ], [ "with none", nil ], [ "Run r1", TASK_LIST ], [ "Run r2", nil ] ],
      page["rows"].map { |row| row.values_at("title", "task_list") }
  end

  test "an Active Run with no Agent session in the last day has the step of its older one" do
    project = turn_on
    stub_runs(run_row("idle", state: "waiting_on_person", time: "2026-09-20T10:00:00Z"), run_row("queued", state: "queued", executions: 0),
      run_row("over", state: "done", active: false))
    sessions = stub_sessions(project, session_row("of idle", run_id: "idle", last: "2026-09-20T09:59:00Z"))
    sign_in_as(@member)

    view = page

    assert_requested sessions.with(body: hash_including("also_runs" => [ "idle" ])), times: 1
    assert_equal [ [ "Run idle", STEP ], [ "Run queued", nil ] ], view["rows"].map { |row| row.values_at("title", "current_step") }
  end

  test "an Agent session with no current step has its title and its last activity" do
    project = turn_on
    stub_runs
    stub_sessions(project, session_row("older capture", step: nil))
    sign_in_as(@member)

    row = page["rows"].sole

    assert_equal [ "older capture", "2026-10-03T09:00:00Z", nil ], row.values_at("title", "last", "current_step")
  end

  test "with nothing at work, the page has no rows" do
    project = turn_on
    stub_runs
    stub_sessions(project)
    sign_in_as(@member)

    assert_equal [ true, [], false ], page.values_at("on", "rows", "more")
  end

  test "the page has at most 500 rows, and says when some are left out" do
    project = turn_on
    stub_runs(run_row("r1", state: "waiting_on_person", executions: 0))
    stub_sessions(project, *Array.new(500) { |i| session_row("s#{i}") })
    sign_in_as(@member)

    view = page

    assert_equal [ 500, "Run r1", true ], [ view["rows"].size, titles(view).first, view["more"] ]
  end

  test "a limit of EventStore that left Agent sessions out is said" do
    project = turn_on
    stub_runs
    stub_sessions(project, more: true)
    sign_in_as(@member)

    assert page["more"]
  end

  test "while the Factory is off, no Runs are read, and the Agent session of a Run has its own row" do
    project = turn_on(factory: false)
    stub_sessions(project, session_row("of r1", run_id: "r1"))
    sign_in_as(@member)

    assert_equal [ "of r1" ], titles(page)
    assert_not_requested :any, %r{/api/v1/}
    assert_no_run_read_from_event_store
  end

  test "with Agent sessions off, the page tells how to turn them on and reads nothing" do
    sign_in_as(@admin)

    assert_equal [ false, true, agent_session_settings_path(org_slug: "acme") ], page.values_at("on", "can_turn_on", "settings_path")
    assert_not_requested :any, %r{/api/}
  end

  test "with Agent sessions off, a member cannot turn them on" do
    sign_in_as(@member)

    assert_equal [ false, false ], page.values_at("on", "can_turn_on")
  end

  test "someone outside the Organization gets 404" do
    turn_on
    sign_in_as(create(:user))

    get fleet_path(org_slug: "acme")

    assert_response :not_found
  end
end
