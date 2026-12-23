# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

# A report whose Agent session the Dispatcher did not record: an old Run with more than one Agent session.
class RunArtifactsSessionTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper
  include McpTestHelper
  include RunDetailsHelper

  DISPATCHER = "http://10.100.0.3:8080"
  FILES = %w[artifacts/report.md artifacts/before.png artifacts/notes.txt].freeze
  NOTE = "The Agent session of this report is not recorded, so its files cannot open."

  setup do
    @organization = create(:organization, slug: "acme", dispatcher_url: DISPATCHER)
    admin = create(:user)
    create(:organization_user, organization: @organization, user: admin, role: :admin)
    @member = create(:user)
    create(:organization_user, organization: @organization, user: @member, role: :member)
    project = AgentSessionsSettings.turn_on(organization: @organization, user: admin,
      entries: [ "github.com/acme/shop" ], confirmed: "1").project
    stub_event_store_runs
    stub_request(:get, %r{\A#{Regexp.escape(EventStore.base_url)}/api/#{project.id}/agent-sessions/[^/]+/artifacts\?})
      .to_return(status: 200, headers: { "Content-Type" => "text/markdown" }, body: "# Report")
    stub_request(:post, "#{EventStore.base_url}/api/#{project.id}/agent-sessions/by-id")
      .to_return(status: 200, headers: JSON_TYPE, body: { agent_sessions: [] }.to_json)
    sign_in_as(@member)
  end

  def old_run(session_id: "")
    run = shared_run("from_before")
    assert_operator run.dig("detail", "sessions").size, :>, 1
    run["detail"]["reports"].last.merge!("session_id" => session_id, "artifacts" => FILES)
    stub_run_read(DISPATCHER, run)
    run
  end

  def page_report(id)
    get run_path(org_slug: "acme", id: id), headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }
    assert_response :success
    response.parsed_body.dig("props", "run", "report")
  end

  test "the page gives the names of the files with no link, and says that the Agent session is not recorded" do
    id = old_run["id"]

    report = page_report(id)

    assert_equal FILES.map { |path| [ path, nil ] }, report["artifacts"].map { |a| a.values_at("path", "url") }
    assert_equal NOTE, report["artifacts_note"]
  end

  test "get_run says that the Agent session of the report is not recorded" do
    report = call_tool(:get_run, user: @member, run: old_run["id"]).json["report"]

    assert_equal [ FILES, NOTE ], report.values_at("artifacts", "artifacts_note")
  end

  test "with the Agent session, each file has its link, and neither says that it is not recorded" do
    session_id = shared_run("from_before").dig("detail", "sessions").first
    id = old_run(session_id: session_id)["id"]

    report = page_report(id)

    assert_equal FILES.map { |path| run_artifacts_path(org_slug: "acme", id: id, path: path) }, report["artifacts"].pluck("url")
    assert_nil report["artifacts_note"]
    assert_nil call_tool(:get_run, user: @member, run: id).json.dig("report", "artifacts_note")
  end
end
