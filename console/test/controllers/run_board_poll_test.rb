# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class RunBoardPollTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper
  include RunDetailsHelper

  DISPATCHER = "http://10.100.0.3:8080"
  SESSION = "9a22e0d4-7b16-4f0c-8e61-5b3c9d0a2e17"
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
  end

  def report_download
    stub_request(:get, "#{EventStore.base_url}/api/#{@project.id}/agent-sessions/#{SESSION}/artifacts")
      .with(query: { path: "artifacts/report.md" })
      .to_return(status: 200, headers: { "Content-Type" => "text/markdown" }, body: "Fixed.")
  end

  test "the board poll asks the Dispatcher for the Run without its detail, and reads nothing from EventStore" do
    stub_event_store_runs
    report = report_download
    run = shared_run("task")
    stub_run_read(DISPATCHER, run)
    sign_in_as(@member)

    get run_path(org_slug: "acme", id: run["id"]), headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest,
      "X-Inertia-Partial-Component" => "Runs/Show", "X-Inertia-Partial-Data" => "run_board" }

    assert_response :success
    assert_equal [ true, "build", HEAD ], response.parsed_body.dig("props", "run_board", "board").values_at("active", "stage", "head_commit")
    assert_run_reads DISPATCHER, run["id"], [ {} ], user: @member, organization: @organization
    assert_no_run_read_from_event_store
    assert_not_requested report
  end

  # The board of a poll of the Run page.
  def polled_board(run)
    stub_run_read(DISPATCHER, run)
    get run_path(org_slug: "acme", id: run["id"]), headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest,
      "X-Inertia-Partial-Component" => "Runs/Show", "X-Inertia-Partial-Data" => "run_board" }
    assert_response :success
    response.parsed_body.dig("props", "run_board", "board")
  end

  test "the board poll gives each subagent of the Run as the Dispatcher gives it, and none for a Run of an older Dispatcher" do
    stub_event_store_runs
    report_download
    run = shared_run("task")
    sign_in_as(@member)

    assert_equal run["subagents"], polled_board(run)["subagents"]

    older = polled_board(run.except("subagents"))
    assert_equal [], older["subagents"]
    assert_equal %w[T1 T2], older["tickets"].pluck("id")
  end
end
