# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class McpListRunsEstimateTest < ActiveSupport::TestCase
  include McpTestHelper
  include DispatcherRunsHelper

  DISPATCHER = "http://10.100.0.3:8080"

  setup do
    @user = create(:user)
    organization = create(:organization, slug: "acme", dispatcher_url: DISPATCHER)
    create(:organization_user, organization: organization, user: @user, role: :member)
    create(:project, organization: organization, slug: "agent-sessions", agent: true)
  end

  test "list_runs leaves out last_event_estimated when the time of each Run is exact" do
    stub_dispatcher_runs(DISPATCHER, runs: [ dispatcher_row("r1", last_event_estimated: false) ])

    got = call_tool(:list_runs, user: @user)

    assert_equal %w[r1], got.rows("runs").pluck("id")
    assert_not_includes got.json.dig("runs", "columns").pluck("name"), "last_event_estimated"
  end
end
