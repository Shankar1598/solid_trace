# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class McpPrGateOlderDispatcherTest < ActiveSupport::TestCase
  include McpTestHelper

  DISPATCHER = "http://10.100.0.3:8080"
  LIST_URL = "#{DISPATCHER}/api/v1/projects"
  SETTINGS_URL = "#{LIST_URL}/shop/settings"
  # The settings of a Dispatcher that is older than the PR gate have no pr_gate.
  SETTINGS = { project: "shop", repository: "bitbucket.org/example/shop", folder: "apps/shop", base_branch: "develop",
               connection: "bitbucket-main", task_list: true, orphaned: false, routes: [] }.freeze

  setup do
    @acme = create(:organization, slug: "acme", dispatcher_url: DISPATCHER)
    @admin = create(:user)
    create(:organization_user, organization: @acme, user: @admin, role: :admin)
    @shop = create(:project, organization: @acme, name: "Shop", slug: "shop", description: "The storefront")
  end

  test "update_project of the PR gate with an older Dispatcher sends no save and says to upgrade it" do
    stub_request(:get, LIST_URL).to_return(json({ projects: [ SETTINGS ] }))
    put = stub_request(:put, SETTINGS_URL).to_return(
      json({ error: "the body must be a JSON object with repository, folder, base_branch and connection" }, status: 400),
    )

    answer = call_tool(:update_project, user: @admin, project: "shop", pr_gate: "enforce", description: "The shop")

    assert answer.error?, answer.text
    assert_not_requested put
    assert_match "Dispatcher", answer.text
    assert_match "PR gate", answer.text
    assert_match(/upgrade/i, answer.text)
    assert_equal "The storefront", @shop.reload.description
  end

  private

  def json(body, status: 200)
    { status: status, headers: { "Content-Type" => "application/json" }, body: body.to_json }
  end
end
