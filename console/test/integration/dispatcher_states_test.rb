# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

# What each reader of Run state says when its Dispatcher gives no answer that it can use. The tests of a
# reader have its other states: runs_controller_test, run_page_dispatcher_test, run_tools_test, get_run_test
# and fleet_dispatcher_test.
class DispatcherStatesTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper
  include McpTestHelper
  include RunDetailsHelper

  DISPATCHER = "http://10.100.0.3:8080"
  OTHER_DISPATCHER = "http://10.100.0.4:7610"
  RUN = "rundetail0000001"
  FILE = "artifacts/cart.png"

  READERS = {
    "the Runs board" => :runs_board, "the List view" => :runs_list, "the Run page" => :run_page, "a Run artifact" => :run_artifact,
    "list_runs" => :list_runs, "get_run" => :get_run,
  }.freeze
  TOOLS = %i[list_runs get_run].freeze

  NO_ANSWER = {
    "refuses the connection" => [ ->(read) { read.to_raise(Errno::ECONNREFUSED.new) },
      "Kitchen is unreachable: Console could not connect to the Dispatcher at #{DISPATCHER} (Connection refused). " \
      "Check that it runs and that Console can reach it at this URL." ],
    "does not answer in time" => [ ->(read) { read.to_timeout },
      "Kitchen is unreachable: The Dispatcher at #{DISPATCHER} did not answer in time. " \
      "Check that it runs and that Console can reach it at this URL." ],
    "answers 503 with its reason" => [
      ->(read) { read.to_return(status: 503, headers: JSON_TYPE, body: { error: "the Dispatcher's SolidTrace token is not active" }.to_json) },
      "The Dispatcher refused the read: The Dispatcher's SolidTrace token is not active" ],
    "is behind a proxy that answers 503" => [ ->(read) { read.to_return(status: 503, body: "<html>Service Unavailable</html>") },
      "Kitchen is unreachable: The Dispatcher at #{DISPATCHER} answered HTTP 503 with no JSON. " \
      "Check that the Dispatcher URL is the Dispatcher's private API." ],
  }.freeze

  # The tests of the reader have these.
  TESTED = {
    runs_board: [ "refuses the connection" ], runs_list: [ "refuses the connection", "does not answer in time" ],
    run_page: [ "does not answer in time" ], run_artifact: [ "does not answer in time" ],
    list_runs: [ "does not answer in time" ], get_run: [ "does not answer in time" ],
  }.freeze

  setup do
    @member = create(:user, name: "Bob")
    @acme = organization("acme", DISPATCHER)
    travel_to Time.utc(2026, 12, 22, 12, 0, 0)
    stub_event_store_runs
    sign_in_as(@member)
  end

  def organization(slug, url)
    create(:organization, slug: slug, dispatcher_url: url).tap do |organization|
      create(:organization_user, organization: organization, user: @member, role: :member)
      agent = create(:project, organization: organization, name: "Agent sessions", slug: "agent-sessions", agent: true)
      stub_request(:get, %r{\A#{Regexp.escape(EventStore.base_url)}/api/#{agent.id}/agent-sessions/[^/]+/artifacts\?})
        .to_return(status: 200, headers: { "Content-Type" => "image/png" }, body: "png of #{slug}")
      stub_request(:post, "#{EventStore.base_url}/api/#{agent.id}/agent-sessions/by-id")
        .to_return(status: 200, headers: JSON_TYPE, body: { agent_sessions: [] }.to_json)
    end
  end

  def props(path)
    get path, headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }
    assert_response :success
    response.parsed_body["props"]
  end

  # Each reader gives what it says in place of Runs (nil when it has them), and the ids or the file that it shows.
  def runs_board(slug)
    list_answer(props(runs_path(org_slug: slug)), "board")
  end

  def runs_list(slug)
    list_answer(props(runs_path(org_slug: slug, view: "list")), "list")
  end

  def list_answer(props, view)
    assert_equal view, props.dig("runs", "view")
    [ notice(props.dig("runs", "dispatcher")), props.dig("runs", "rows").pluck("id") ]
  end

  def run_page(slug)
    view = props(run_path(org_slug: slug, id: RUN))["run"]
    said = notice(view["dispatcher"])
    if said
      assert_equal [ RUN, false ], [ view.dig("run", "id"), view.dig("stop", "can") ]
      assert_equal [ nil, [], [], nil ], [ view.dig("run", "state").presence, view["executions"], view["events"], view["report"] ]
    end
    [ said, view.dig("run", "state").present? ? [ view.dig("run", "id") ] : [] ]
  end

  def run_artifact(slug)
    get run_artifacts_path(org_slug: slug, id: RUN, path: FILE)
    return [ nil, [ response.body ] ] if response.successful?

    assert_response :service_unavailable
    [ response.body, [] ]
  end

  def list_runs(slug)
    got = call_tool(:list_runs, user: @member, organization: slug)
    got.error? ? [ got.text, [] ] : [ nil, got.rows("runs").pluck("id") ]
  end

  def get_run(slug)
    got = call_tool(:get_run, user: @member, organization: slug, run: RUN)
    got.error? ? [ got.text, [] ] : [ nil, [ got.json.dig("run", "id") ] ]
  end

  def notice(dispatcher)
    dispatcher["state"] == "ok" ? nil : dispatcher.values_at("title", "message").join(": ")
  end

  def each_read(url)
    yield stub_request(:get, "#{url}/api/v1/runs").with(query: hash_including({}))
    yield stub_request(:get, run_read(url, RUN))
  end

  def needs_upgrade(reader)
    "The Dispatcher needs an upgrade: The Dispatcher at #{DISPATCHER} is v0.35.1. " \
      "This #{TOOLS.include?(reader) ? "tool" : "page"} needs v0.36.0 or later."
  end

  READERS.each do |name, reader|
    NO_ANSWER.except(*TESTED.fetch(reader)).each do |fault, (answer, text)|
      test "#{name} gives the reason when the Dispatcher #{fault}" do
        each_read(DISPATCHER, &answer)

        assert_equal [ text, [] ], send(reader, "acme")
        assert_no_run_read_from_event_store
      end
    end

    # RunsControllerTest has this one of the List view.
    next if reader == :runs_list

    test "#{name} asks for an upgrade only in the Organization whose Dispatcher is older" do
      organization("other", OTHER_DISPATCHER)
      stub_old_dispatcher(DISPATCHER)
      stub_old_run_read(DISPATCHER, RUN)
      stub_dispatcher_runs(OTHER_DISPATCHER, runs: [ dispatcher_row(RUN) ])
      stub_run_read(OTHER_DISPATCHER, shared_run("task"))

      assert_equal [ nil, [ reader == :run_artifact ? "png of other" : RUN ] ], send(reader, "other")
      assert_not_requested :any, %r{\A#{Regexp.escape(DISPATCHER)}}
      assert_equal [ needs_upgrade(reader), [] ], send(reader, "acme")
      assert_no_run_read_from_event_store
    end
  end

  test "the Issues, Logs and Traces pages make no Dispatcher call" do
    shop = create(:project, organization: @acme, name: "Shop", slug: "shop")
    issue = create(:issue, project: shop)
    create(:issue_fingerprint, issue: issue)
    stub_request(:any, %r{\A#{Regexp.escape(DISPATCHER)}}).to_raise(Errno::ECONNREFUSED)
    stub_request(:any, %r{\A#{Regexp.escape(EventStore.base_url)}})
      .to_return(status: 503, headers: JSON_TYPE, body: { error: "ClickHouse does not answer" }.to_json)

    { "Issues/Index" => issues_path(org_slug: "acme"), "Issues/Show" => project_issue_path(shop, issue, org_slug: "acme"),
      "Logs/Index" => project_logs_path(shop, org_slug: "acme"), "Traces/Show" => trace_path(org_slug: "acme", trace_id: "a" * 32) }.each do |component, path|
      props(path)
      assert_equal component, response.parsed_body["component"]
    end
    assert_not_requested :any, %r{\A#{Regexp.escape(DISPATCHER)}}
  end
end
