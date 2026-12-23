# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class RunPageOutcomeTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper
  include PrOutcomesHelper

  DISPATCHER = "http://10.100.0.3:8080"

  test "the Run page shows no outcome row, and each other event" do
    organization = create(:organization, slug: "acme", dispatcher_url: DISPATCHER)
    admin = create(:user, name: "Ada")
    create(:organization_user, organization: organization, user: admin, role: :admin)
    project = AgentSessionsSettings.turn_on(organization: organization, user: admin,
      entries: [ "github.com/acme/shop" ], confirmed: "1").project
    stub_request(:get, %r{\A#{Regexp.escape(EventStore.base_url)}/api/#{project.id}/agent-sessions/[^/]+/artifacts\?})
      .to_return(status: 200, headers: { "Content-Type" => "text/markdown" }, body: "# Report")
    travel_to Time.utc(2026, 12, 22, 12, 0, 0)
    sign_in_as(admin)
    run = run_with_outcome("reverted")
    stub_run_read(DISPATCHER, run)

    get run_path(org_slug: "acme", id: run["id"]), headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }

    assert_response :success
    view = response.parsed_body["props"]["run"]
    assert_equal shared_run("task")["detail"]["events"].pluck("run.seq"), view["events"].pluck("seq")
    assert_no_match(/outcome_row|people_commits|open_seconds/, view.to_json)
    assert_no_match run["detail"]["outcome"]["revert"]["commit"], view.to_json
  end
end
