# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class RunBoardPollTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper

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
  end

  def run_read
    attributes = { "run.id" => "run_1", "run.seq" => 2, "event.kind" => "report", "event.id" => "run_1-2", "run.state" => "done",
                   "run.reason" => "", "run.trigger" => "cli", "run.title" => "Fix the cart total", "run.executions" => 1,
                   "run.base_branch" => "develop", "run.pr.url" => "", "run.pr.outcome" => "", "factory.project" => "shop",
                   "repository" => "bitbucket.org/acme/shop", "folder" => "web", "actor.kind" => "person", "actor.id" => "7",
                   "actor.name" => "Ana", "agent.session_id" => SESSION, "report.outcome" => "done", "report.summary" => "Fixed.",
                   "report.checks" => [], "report.artifacts" => [ "artifacts/report.md" ] }
    event = { id: "log-2", time: "2026-10-03T10:30:00Z", level: "info", message: "Run run_1: report",
              service: "bitbucket.org/acme/shop", attributes: attributes }
    run = { id: "run_1", seq: 2, time: event[:time], kind: "report", run_kind: "task", state: "done", reason: "", project: "shop",
            repository: "bitbucket.org/acme/shop", folder: "web", base_branch: "develop", trigger: "cli", title: "Fix the cart total",
            actor: { kind: "person", id: "7", name: "Ana" }, pr: { url: "", outcome: "" }, executions: 1, active: false, closed: false }
    stub_request(:get, "#{EventStore.base_url}/api/#{@project.id}/runs/run_1")
      .to_return(status: 200, headers: { "Content-Type" => "application/json" }, body: { run: run, events: [ event ] }.to_json)
  end

  def report_download
    stub_request(:get, "#{EventStore.base_url}/api/#{@project.id}/agent-sessions/#{SESSION}/artifacts")
      .with(query: { path: "artifacts/report.md" })
      .to_return(status: 200, headers: { "Content-Type" => "text/markdown" }, body: "Fixed.")
  end

  test "the board poll asks the Dispatcher for the board and reads no Run and no report.md from EventStore" do
    run_read_stub = run_read
    report_stub = report_download
    dispatcher = stub_request(:get, "#{DISPATCHER}/api/v1/runs/run_1")
      .to_return(status: 200, headers: { "Content-Type" => "application/json" },
        body: { id: "run_1", memory: [], stage: "build", head_commit: HEAD, active: true, tickets: [] }.to_json)
    sign_in_as(@member)

    get run_path(org_slug: "acme", id: "run_1"), headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest,
      "X-Inertia-Partial-Component" => "Runs/Show", "X-Inertia-Partial-Data" => "run_board" }

    assert_response :success
    assert_equal [ true, "build", HEAD ], response.parsed_body.dig("props", "run_board", "board").values_at("active", "stage", "head_commit")
    assert_requested dispatcher
    assert_not_requested run_read_stub
    assert_not_requested report_stub
  end
end
