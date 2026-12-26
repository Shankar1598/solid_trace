# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class RunsControllerTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper
  include DispatcherRunsHelper

  DISPATCHER = "http://10.100.0.3:8080"
  OTHER_DISPATCHER = "http://10.100.0.4:7610"

  setup do
    @organization = create(:organization, slug: "acme")
    @admin = create(:user, name: "Ada")
    create(:organization_user, organization: @organization, user: @admin, role: :admin)
    @member = create(:user, name: "Bob")
    create(:organization_user, organization: @organization, user: @member, role: :member)
    @shop = create(:project, organization: @organization, name: "Shop", slug: "shop")
    @organization.update!(dispatcher_url: DISPATCHER)
    travel_to Time.utc(2026, 12, 22, 12, 0, 0)
    stub_event_store_runs
  end

  def turn_on
    AgentSessionsSettings.turn_on(organization: @organization, user: @admin, entries: [ "github.com/acme/shop" ], confirmed: "1").project
  end

  def page(organization: "acme", **params)
    get runs_path(org_slug: organization, **params), headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }
    assert_response :success
    assert_equal "Runs/Index", response.parsed_body["component"]
    response.parsed_body.dig("props", "runs")
  end

  def list_query(user: @member)
    dispatcher_list_query(DISPATCHER, user: user, organization: @organization)
  end

  test "the List view gives the Runs of the last 30 days as the Dispatcher gives them, and EventStore gets no Run read" do
    turn_on
    stub_dispatcher_runs(DISPATCHER)
    sign_in_as(@member)

    view = page(view: "list")

    assert_equal "list", view["view"]
    assert_equal shared_run_rows.pluck("id"), view["rows"].pluck("id")
    assert_equal({ "from" => Time.utc(2026, 11, 22, 12), "to" => Time.utc(2026, 12, 22, 12), "limit" => "500" }, list_query)
    assert_no_run_read_from_event_store
    assert_not_requested :get, "#{DISPATCHER}/api/v1/status"
    assert view["on"]
    assert_equal "ok", view.dig("dispatcher", "state")
    assert_equal "30d", view.dig("range", "span")
    assert_equal({ "project" => nil, "state" => nil }, view["filters"])
    assert_equal [ { "name" => "Shop", "slug" => "shop" } ], view["projects"]
    assert_equal false, view["more"]
  end

  # Reads the page's Runs again, as the board does: an Inertia partial reload of the page's own URL.
  def poll(**params)
    get runs_path(org_slug: "acme", **params), headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest,
      "X-Inertia-Partial-Component" => "Runs/Index", "X-Inertia-Partial-Data" => "runs" }
    assert_response :success
    response.parsed_body.dig("props", "runs")
  end

  def assert_no_event_store_call
    assert_not_requested :any, %r{\A#{Regexp.escape(EventStore.base_url)}}
  end

  test "the page opens on the board, which reads only the active Runs, of any time, and makes no EventStore call" do
    turn_on
    stub_dispatcher_runs(DISPATCHER)
    sign_in_as(@member)
    WebMock.reset_executed_requests!

    view = page

    assert_equal "board", view["view"]
    assert_equal({ "active" => "1", "limit" => "500" }, list_query)
    active = shared_run_rows.select { |row| row["active"] }
    assert_equal active.pluck("id"), view["rows"].pluck("id")
    assert_includes view["rows"].pluck("run_kind"), "environment", "the board counts the dev environments that it leaves out"
    assert_equal "ok", view.dig("dispatcher", "state")
    assert_no_event_store_call
  end

  test "view=board opens the board, and so does a view that does not exist" do
    turn_on
    stub_dispatcher_runs(DISPATCHER)
    sign_in_as(@member)

    %w[board kanban].each do |name|
      WebMock.reset_executed_requests!

      assert_equal "board", page(view: name)["view"], name
      assert_equal({ "active" => "1", "limit" => "500" }, list_query, name)
    end
  end

  test "a URL with a state or a range and no view opens the List view, so that an old link shows the same rows" do
    turn_on
    stub_dispatcher_runs(DISPATCHER)
    sign_in_as(@member)

    [ { state: "done" }, { range: "7d" }, { from: "2026-12-01T00:00:00Z", to: "2026-12-08T00:00:00Z" },
      { project: "shop", state: "queued" } ].each do |params|
      WebMock.reset_executed_requests!

      assert_equal "list", page(**params)["view"], params.inspect
      query = list_query
      assert_not_includes query, "active", params.inspect
      assert_includes query, "from", params.inspect
    end
  end

  test "a URL with only a Project opens the board of that Project" do
    turn_on
    stub_dispatcher_runs(DISPATCHER)
    sign_in_as(@member)

    view = page(project: "shop")

    assert_equal "board", view["view"]
    assert_equal({ "active" => "1", "limit" => "500", "project" => "shop" }, list_query)
    assert_equal "shop", view.dig("filters", "project")
  end

  test "the board does not use the state and the range of its URL, and keeps them for the List view" do
    turn_on
    stub_dispatcher_runs(DISPATCHER)
    sign_in_as(@member)

    view = page(view: "board", project: "shop", state: "done", range: "7d")

    assert_equal "board", view["view"]
    assert_equal({ "active" => "1", "limit" => "500", "project" => "shop" }, list_query)
    assert_equal({ "project" => "shop", "state" => "done" }, view["filters"])
    assert_equal "7d", view.dig("range", "span")
  end

  test "a refresh of the board is one read of the active Runs, and makes no EventStore call" do
    turn_on
    stub_dispatcher_runs(DISPATCHER)
    sign_in_as(@member)
    WebMock.reset_executed_requests!

    view = poll(project: "shop")

    assert_equal "board", view["view"]
    assert_equal shared_run_rows.select { |row| row["active"] }.pluck("id"), view["rows"].pluck("id")
    assert_equal({ "active" => "1", "limit" => "500", "project" => "shop" }, list_query)
    assert_no_event_store_call
  end

  test "when the Dispatcher does not answer, the board says that Kitchen is unreachable" do
    turn_on
    stub_request(:get, "#{DISPATCHER}/api/v1/runs").with(query: hash_including({})).to_raise(Errno::ECONNREFUSED)
    sign_in_as(@member)

    view = page

    assert_equal [ "board", [] ], view.values_at("view", "rows")
    assert_equal [ "unreachable", "Kitchen is unreachable" ], view["dispatcher"].values_at("state", "title")
    assert_match DISPATCHER, view.dig("dispatcher", "message")
  end

  test "each row has the fields that the List view shows, and the Run stage and the ticket counts" do
    turn_on
    stub_dispatcher_runs(DISPATCHER)
    sign_in_as(@member)

    rows = page(view: "list")["rows"].index_by { |row| row["id"] }

    assert_equal shared_run_rows.pluck("id").sort, rows.keys.sort
    waiting = rows["runwaitsperson01"]
    assert_equal({ "state" => "waiting_on_person", "reason" => "needs a person", "active" => true, "closed" => false, "run_kind" => "task",
                   "project" => "shop", "repository" => "bitbucket.org/example/shop", "folder" => "web", "base_branch" => "main",
                   "trigger" => "person", "title" => "Fix the cart total", "question" => "Which rule wins?",
                   "actor" => { "kind" => "person", "id" => "7", "name" => "Ana" }, "pr" => { "url" => "", "outcome" => "" }, "executions" => 2, "time_estimated" => false,
                   "stage" => "build", "tickets" => 6, "tickets_done" => 2 },
      waiting.slice("state", "reason", "active", "closed", "run_kind", "project", "repository", "folder", "base_branch", "trigger", "title",
        "question", "actor", "pr", "executions", "time_estimated", "stage", "tickets", "tickets_done"))
    assert_equal Time.iso8601("2026-12-22T10:00:00.123456Z"), Time.iso8601(waiting["time"])
    assert_equal [ "environment", "dev-us-east1", "env-runtakenover0001" ], rows["runtakenover0001"].values_at("run_kind", "machine_kind", "vm")
    merged = rows["runmerged0000001"]
    assert_equal [ false, true, "schedule", "Nightly fixes" ], [ merged["active"], merged["closed"], merged.dig("actor", "kind"), merged.dig("actor", "name") ]
    assert_equal({ "url" => "https://bitbucket.org/example/shop/pull-requests/8", "outcome" => "merged" }, merged["pr"])
    assert_equal true, rows["runfailed0000001"]["time_estimated"]
  end

  test "each row has the subagents that work now, and an empty list with none and with an older Dispatcher" do
    turn_on
    stub_dispatcher_runs(DISPATCHER)
    sign_in_as(@member)

    rows = page["rows"].index_by { |row| row["id"] }

    waiting = shared_run_rows.find { |row| row["id"] == "runwaitsperson01" }
    assert_equal [ "T3", "" ], waiting["subagents"].pluck("ticket")
    assert_equal waiting["subagents"], rows["runwaitsperson01"]["subagents"]
    assert_equal [], rows["runqueued0000001"]["subagents"]

    stub_dispatcher_runs(DISPATCHER, runs: shared_run_rows.map { |row| row.except("subagents") })
    assert_equal [ [] ], page["rows"].pluck("subagents").uniq
  end

  test "when the Dispatcher cut the list at its limit, the page says that there are more Runs" do
    turn_on
    stub_dispatcher_runs(DISPATCHER, more: true)
    sign_in_as(@member)

    assert_equal true, page(view: "list")["more"]
  end

  test "each state of a Run (GLOSSARY, Run) is a choice of the state filter and goes to the Dispatcher" do
    turn_on
    states = %w[queued running waiting_on_person waiting_on_account_limit taken_over done failed stopped]
    sign_in_as(@member)

    states.each do |state|
      WebMock.reset_executed_requests!
      stub_dispatcher_runs(DISPATCHER, runs: [])

      view = page(state: state)

      assert_equal state, list_query["state"]
      assert_equal state, view.dig("filters", "state")
      assert_equal states, view["states"]
    end
  end

  test "the Project filter is trimmed, and a blank one is not sent" do
    turn_on
    stub_dispatcher_runs(DISPATCHER, runs: [])
    sign_in_as(@member)

    assert_nil page(view: "list", project: "  ").dig("filters", "project")
    assert_not_includes list_query, "project"

    WebMock.reset_executed_requests!
    assert_equal "shop", page(view: "list", project: "shop ").dig("filters", "project")
    assert_equal "shop", list_query["project"]
  end

  test "the Project and state filters in the URL go to the Dispatcher and come back on the page" do
    turn_on
    stub_dispatcher_runs(DISPATCHER, runs: [])
    sign_in_as(@member)

    view = page(project: "shop", state: "waiting_on_person")

    assert_equal [ "shop", "waiting_on_person" ], list_query.values_at("project", "state")
    assert_equal({ "project" => "shop", "state" => "waiting_on_person" }, view["filters"])
  end

  test "a longer range, or a start and an end, is the member's choice" do
    turn_on
    stub_dispatcher_runs(DISPATCHER)
    sign_in_as(@member)

    view = page(range: "90d")

    assert_equal [ Time.utc(2026, 9, 23, 12), Time.utc(2026, 12, 22, 12) ], list_query.values_at("from", "to")
    assert_equal "90d", view.dig("range", "span")

    WebMock.reset_executed_requests!
    page(from: "2026-12-01T00:00:00.000Z", to: "2026-12-08T00:00:00.500Z")

    assert_equal [ Time.utc(2026, 12, 1), Time.iso8601("2026-12-08T00:00:00.500Z") ], list_query.values_at("from", "to")
  end

  test "a state that is not a Run's state is not sent, and a range that cannot be read is the default" do
    turn_on
    stub_dispatcher_runs(DISPATCHER, runs: [])
    sign_in_as(@member)

    view = page(range: "forever", state: "sleeping")

    query = list_query
    assert_not_includes query, "state"
    assert_equal Time.utc(2026, 11, 22, 12), query["from"]
    assert_equal({ "project" => nil, "state" => nil }, view["filters"])
    assert_equal "30d", view.dig("range", "span")
    assert_equal [], view["rows"]
  end

  def assert_notice(state, title, message, view = page(state: "done"))
    assert_equal({ "state" => state, "title" => title, "message" => message }, view["dispatcher"])
    assert_equal [], view["rows"]
    assert_equal false, view["more"]
    assert_equal "done", view.dig("filters", "state"), "the filters stay"
    assert_equal [ { "name" => "Shop", "slug" => "shop" } ], view["projects"]
    assert_no_run_read_from_event_store
  end

  test "with no Dispatcher URL, the page says that the Factory is off, and reads nothing" do
    turn_on
    @organization.update!(dispatcher_url: nil)
    sign_in_as(@member)

    assert_notice "off", "The Factory is off",
      "The Organization acme has no Dispatcher URL. An Instance admin sets it in Settings → Instance."
    assert_not_requested :any, %r{/api/v1/}
  end

  test "when the Dispatcher does not answer, the page says that Kitchen is unreachable, with its address" do
    turn_on
    stub_request(:get, "#{DISPATCHER}/api/v1/runs").with(query: hash_including({})).to_raise(Errno::ECONNREFUSED)
    sign_in_as(@member)

    view = page(state: "done")

    assert_notice "unreachable", "Kitchen is unreachable", view.dig("dispatcher", "message"), view
    assert_match "Console could not connect to the Dispatcher at #{DISPATCHER}", view.dig("dispatcher", "message")
  end

  test "a Dispatcher that takes the read and does not answer holds the page for a few seconds, not for a retry" do
    turn_on
    sign_in_as(@member)
    server = TCPServer.new("127.0.0.1", 0)
    @organization.update!(dispatcher_url: "http://127.0.0.1:#{server.addr[1]}")
    WebMock.disable_net_connect!(allow: "127.0.0.1:#{server.addr[1]}")
    started = Process.clock_gettime(Process::CLOCK_MONOTONIC)

    view = page

    assert_equal "unreachable", view.dig("dispatcher", "state")
    assert_match "did not answer in time", view.dig("dispatcher", "message")
    assert_operator Process.clock_gettime(Process::CLOCK_MONOTONIC) - started, :<, 6
  ensure
    WebMock.disable_net_connect!
    server&.close
  end

  test "when the Dispatcher refuses the read, the page gives its reason" do
    turn_on
    stub_request(:get, "#{DISPATCHER}/api/v1/runs").with(query: hash_including({}))
      .to_return(status: 403, headers: { "Content-Type" => "application/json" },
                 body: { error: "this Dispatcher serves the Organization other, not acme" }.to_json)
    sign_in_as(@member)

    assert_notice "refused", "The Dispatcher refused the read", "This Dispatcher serves the Organization other, not acme"
  end

  test "an older Dispatcher gives an upgrade notice with both versions, and none of its Runs" do
    turn_on
    stub_old_dispatcher(DISPATCHER)
    sign_in_as(@member)

    assert_notice "upgrade", "The Dispatcher needs an upgrade",
      "The Dispatcher at #{DISPATCHER} is v0.35.1. This page needs v0.36.0 or later."
  end

  test "an older Dispatcher whose version Console cannot read still gives the upgrade notice" do
    turn_on
    stub_old_dispatcher(DISPATCHER, version: nil)
    sign_in_as(@member)

    view = page(state: "done")

    assert_notice "upgrade", "The Dispatcher needs an upgrade", view.dig("dispatcher", "message"), view
    [ DISPATCHER, "a version that Console could not read", "This page needs v0.36.0 or later." ].each do |text|
      assert_includes view.dig("dispatcher", "message"), text
    end
  end

  test "a new Dispatcher with a development version is not an older one" do
    turn_on
    stub_dispatcher_runs(DISPATCHER, runs: [])
    stub_request(:get, "#{DISPATCHER}/api/v1/status").to_return(status: 200, body: { version: "dev", solidtrace: {} }.to_json)
    sign_in_as(@member)

    assert_equal "ok", page.dig("dispatcher", "state")
  end

  test "with no Agent Project, the page says that Runs are recorded there and reads nothing" do
    sign_in_as(@member)

    view = page

    assert_equal false, view["on"]
    assert_no_run_read_from_event_store
    assert_not_requested :any, %r{/api/v1/}
  end

  test "a person outside the Organization gets 404, and the Dispatcher gets no read" do
    turn_on
    sign_in_as(create(:user))

    get runs_path(org_slug: "acme")

    assert_response :not_found
    assert_not_requested :any, %r{/api/v1/}
  end

  test "each Organization reads its own Dispatcher, also when the other one's Dispatcher is older" do
    turn_on
    other = create(:organization, slug: "other", dispatcher_url: OTHER_DISPATCHER)
    create(:organization_user, organization: other, user: @admin, role: :admin)
    AgentSessionsSettings.turn_on(organization: other, user: @admin, entries: [ "github.com/other/app" ], confirmed: "1")
    stub_old_dispatcher(DISPATCHER)
    stub_dispatcher_runs(OTHER_DISPATCHER, runs: [ dispatcher_row("run_other") ])
    sign_in_as(@admin)

    theirs = page(organization: "other")

    assert_equal [ "run_other" ], theirs["rows"].pluck("id")
    assert_equal "ok", theirs.dig("dispatcher", "state")
    dispatcher_list_query(OTHER_DISPATCHER, user: @admin, organization: other)
    assert_not_requested :any, %r{\A#{Regexp.escape(DISPATCHER)}}

    ours = page

    assert_equal "upgrade", ours.dig("dispatcher", "state")
    assert_equal [], ours["rows"]
    list_query(user: @admin)
  end
end
