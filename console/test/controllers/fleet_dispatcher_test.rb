# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

# The Fleet reads its Runs from the Dispatcher and its Agent sessions from EventStore. Each read can fail alone.
class FleetDispatcherTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper
  include RunDetailsHelper

  DISPATCHER = "http://10.100.0.3:8080"
  OTHER_DISPATCHER = "http://10.100.0.4:7610"
  OK = { "state" => "ok", "title" => nil, "message" => nil }.freeze
  STEP = { "agent_text" => "Reading the cart", "last_line_kind" => "assistant/text" }.freeze
  WAITS = "runwaitsperson01"
  TAKEN = "runtakenover0001"

  setup do
    @organization = create(:organization, slug: "acme", dispatcher_url: DISPATCHER)
    @admin = create(:user, name: "Ada")
    create(:organization_user, organization: @organization, user: @admin, role: :admin)
    @member = create(:user, name: "Bob")
    create(:organization_user, organization: @organization, user: @member, role: :member)
    @project = turn_on(@organization)
    travel_to Time.utc(2026, 12, 22, 12, 0, 0)
    stub_event_store_runs
    sign_in_as(@member)
  end

  def turn_on(organization)
    AgentSessionsSettings.turn_on(organization: organization, user: @admin, entries: [ "github.com/#{organization.slug}/shop" ], confirmed: "1").project
  end

  def session_row(title, last:, run_id: "")
    { id: SecureRandom.uuid, title: title, first: "2026-12-22T08:00:00Z", last: last, user_id: run_id.empty? ? @member.id : 0,
      repository: "github.com/acme/shop", folder: "", run_id: run_id, project: run_id.empty? ? "" : "shop", current_step: STEP }
  end

  def stub_sessions(*sessions, project: @project)
    stub_request(:post, sessions_url(project))
      .to_return(status: 200, headers: JSON_TYPE, body: { agent_sessions: sessions, more: false }.to_json)
  end

  def stub_two_sessions
    stub_sessions(session_row("of the Run", last: "2026-12-22T11:00:00Z", run_id: WAITS), session_row("of Bob", last: "2026-12-22T11:30:00Z"))
  end

  def sessions_url(project = @project)
    "#{EventStore.base_url}/api/#{project.id}/agent-sessions"
  end

  def list_read
    stub_request(:get, "#{DISPATCHER}/api/v1/runs").with(query: hash_including({}))
  end

  def fleet(organization: "acme")
    get fleet_path(org_slug: organization), headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }
    assert_response :success
    assert_equal "Fleet/Index", response.parsed_body["component"]
    response.parsed_body.dig("props", "fleet")
  end

  # The Agent sessions show as with the Factory off: each has its own row, also one of a Run.
  def assert_only_sessions(state, title, message)
    WebMock.reset_executed_requests!
    view = fleet
    assert_equal({ "state" => state, "title" => title, "message" => message }, view["dispatcher"])
    assert_equal({ "available" => true }, view["event_store"])
    assert_equal [ [ "agent_session", "of Bob", STEP ], [ "agent_session", "of the Run", STEP ] ],
      view["rows"].map { |row| row.values_at("kind", "title", "current_step") }
    assert_equal({ "id" => WAITS, "project" => "shop" }, view["rows"].last["run"])
    assert_equal false, view["more"]
    assert_requested(:post, sessions_url, times: 1) { |request| JSON.parse(request.body)["also_runs"].blank? }
    assert_no_run_read_from_event_store
  end

  test "the Run rows and their questions come from one read of the Dispatcher, with the current step of the Agent session" do
    stub_dispatcher_runs(DISPATCHER)
    stub_sessions(session_row("of the Run", last: "2026-12-22T09:59:00Z", run_id: WAITS), session_row("of Bob", last: "2026-12-22T11:30:00Z"),
      session_row("of the dev environment", last: "2026-12-22T09:45:00Z", run_id: TAKEN))

    view = fleet

    assert_equal [ OK, { "available" => true }, false ], view.values_at("dispatcher", "event_store", "more")
    assert_equal [ WAITS, nil, "runqueued0000001", TAKEN, "runaccountlimit1", "runopenpr0000001" ],
      view["rows"].map { |row| row["id"] if row["kind"] == "run" }
    assert_equal({
      "kind" => "run", "id" => WAITS, "title" => "Fix the cart total", "person" => nil, "run" => { "id" => WAITS, "project" => "shop" },
      "repository" => "bitbucket.org/example/shop", "folder" => "web", "current_step" => STEP, "task_list" => nil,
      "last" => "2026-12-22T10:00:00.123456Z", "state" => "waiting_on_person", "reason" => "needs a person", "question" => "Which rule wins?",
    }, view["rows"].first)
    assert_equal [ "", "taken_over", "taken over by Ana", nil, "2026-12-22T09:45:00Z", STEP ],
      view["rows"].find { |row| row["id"] == TAKEN }.values_at("title", "state", "reason", "question", "last", "current_step")
    assert_nil view["rows"].find { |row| row["id"] == "runqueued0000001" }["current_step"]
    assert_not_includes view, "questions_missing"
    dispatcher_list_query(DISPATCHER, user: @member, organization: @organization)
    assert_no_run_read_from_event_store
  end

  test "EventStore gets the ids of the Active Runs that started, for the current step of each" do
    stub_dispatcher_runs(DISPATCHER)
    stub_sessions

    fleet

    assert_requested(:post, sessions_url, times: 1) do |request|
      Array(JSON.parse(request.body)["also_runs"]).sort == %w[runaccountlimit1 runopenpr0000001 runtakenover0001 runwaitsperson01]
    end
  end

  test "a limit that left Active Runs out is said, but not one that left out only Runs that are not Active" do
    stub_sessions
    rows = []
    list_read.to_return do |request|
      query = request.uri.query_values
      asked = query["active"] == "1" ? rows.select { |row| row["active"] } : rows
      limit = (query["limit"] || 100).to_i
      { status: 200, headers: JSON_TYPE, body: { runs: asked.first(limit), more: asked.size > limit }.to_json }
    end

    rows = Array.new(501) { |i| dispatcher_row("active#{i}") }
    view = fleet
    assert_equal [ 500, true ], [ view["rows"].size, view["more"] ]

    rows = [ dispatcher_row("active") ] + Array.new(500) { |i| dispatcher_row("over#{i}", state: "done", active: false) }
    view = fleet
    assert_equal [ [ "active" ], false ], [ view["rows"].pluck("id"), view["more"] ]
  end

  test "when the Dispatcher does not answer, the page says that Kitchen is unreachable and shows the Agent sessions" do
    stub_two_sessions

    list_read.to_raise(Errno::ECONNREFUSED.new)
    assert_only_sessions "unreachable", "Kitchen is unreachable",
      "Console could not connect to the Dispatcher at #{DISPATCHER} (Connection refused). Check that it runs and that Console can reach it at this URL."

    list_read.to_timeout
    assert_only_sessions "unreachable", "Kitchen is unreachable",
      "The Dispatcher at #{DISPATCHER} did not answer in time. Check that it runs and that Console can reach it at this URL."

    list_read.to_return(status: 503, body: "<html>Service Unavailable</html>")
    assert_only_sessions "unreachable", "Kitchen is unreachable",
      "The Dispatcher at #{DISPATCHER} answered HTTP 503 with no JSON. Check that the Dispatcher URL is the Dispatcher's private API."
  end

  test "when the Dispatcher refuses the read, the page gives its reason and shows the Agent sessions" do
    stub_two_sessions

    list_read.to_return(status: 503, headers: JSON_TYPE, body: { error: "the Dispatcher's SolidTrace token is not active" }.to_json)
    assert_only_sessions "refused", "The Dispatcher refused the read", "The Dispatcher's SolidTrace token is not active"

    list_read.to_return(status: 403, headers: JSON_TYPE, body: { error: "this Dispatcher serves the Organization other, not acme" }.to_json)
    assert_only_sessions "refused", "The Dispatcher refused the read", "This Dispatcher serves the Organization other, not acme"
  end

  test "an older Dispatcher gives an upgrade notice with both versions, none of its Runs, and the Agent sessions" do
    stub_two_sessions
    stub_old_dispatcher(DISPATCHER)

    assert_only_sessions "upgrade", "The Dispatcher needs an upgrade",
      "The Dispatcher at #{DISPATCHER} is v0.35.1. This page needs v0.36.0 or later."
  end

  test "a Dispatcher that takes the read and does not answer holds the page for a few seconds, not for a retry" do
    stub_two_sessions
    server = TCPServer.new("127.0.0.1", 0)
    @organization.update!(dispatcher_url: "http://127.0.0.1:#{server.addr[1]}")
    WebMock.disable_net_connect!(allow: "127.0.0.1:#{server.addr[1]}")
    started = Process.clock_gettime(Process::CLOCK_MONOTONIC)

    view = fleet

    assert_equal "unreachable", view.dig("dispatcher", "state")
    assert_equal [ "of Bob", "of the Run" ], view["rows"].pluck("title")
    assert_operator Process.clock_gettime(Process::CLOCK_MONOTONIC) - started, :<, 6
  ensure
    WebMock.disable_net_connect!
    server&.close
  end

  test "with no Dispatcher URL, the page shows the Agent sessions and reads no Run" do
    @organization.update!(dispatcher_url: nil)
    stub_two_sessions

    assert_only_sessions "off", "The Factory is off",
      "The Organization acme has no Dispatcher URL. An Instance admin sets it in Settings → Instance."
    assert_not_requested :any, %r{/api/v1/}
  end

  test "when EventStore does not answer, the page says why and shows the Runs with their questions" do
    stub_dispatcher_runs(DISPATCHER)
    stub_request(:post, sessions_url).to_return(status: 500, headers: JSON_TYPE, body: { error: "Internal error" }.to_json)

    view = fleet

    assert_equal OK, view["dispatcher"]
    assert_equal false, view.dig("event_store", "available")
    assert_match(/\AEventStore can't read the Agent sessions: /, view.dig("event_store", "error"))
    assert_equal [ WAITS, "runqueued0000001", TAKEN, "runaccountlimit1", "runopenpr0000001" ], view["rows"].pluck("id")
    assert_equal [ "Which rule wins?", nil, "2026-12-22T10:00:00.123456Z" ], view["rows"].first.values_at("question", "current_step", "last")

    stub_request(:post, sessions_url).to_timeout
    assert_equal [ 5, false ], [ fleet["rows"].size, fleet.dig("event_store", "available") ]
    assert_no_run_read_from_event_store
  end

  test "when neither answers, the page says both and has no rows" do
    list_read.to_raise(Errno::ECONNREFUSED.new)
    stub_request(:post, sessions_url).to_timeout

    view = fleet

    assert_equal [ "unreachable", false, [], false ],
      [ view.dig("dispatcher", "state"), view.dig("event_store", "available"), view["rows"], view["more"] ]
  end

  test "each Organization reads its own Dispatcher, also when the other one's Dispatcher is older" do
    other = create(:organization, slug: "other", dispatcher_url: OTHER_DISPATCHER)
    [ @admin, @member ].each { |user| create(:organization_user, organization: other, user: user, role: :admin) }
    stub_sessions(project: turn_on(other))
    stub_two_sessions
    stub_old_dispatcher(DISPATCHER)
    stub_dispatcher_runs(OTHER_DISPATCHER, runs: [ dispatcher_row("run_other") ])

    theirs = fleet(organization: "other")

    assert_equal [ OK, [ "run_other" ] ], [ theirs["dispatcher"], theirs["rows"].pluck("id") ]
    dispatcher_list_query(OTHER_DISPATCHER, user: @member, organization: other)
    assert_not_requested :any, %r{\A#{Regexp.escape(DISPATCHER)}}

    ours = fleet

    assert_equal [ "upgrade", [ "of Bob", "of the Run" ] ], [ ours.dig("dispatcher", "state"), ours["rows"].pluck("title") ]
  end
end
