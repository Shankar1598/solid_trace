# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class McpPrGateToolsTest < ActiveSupport::TestCase
  include McpTestHelper

  DISPATCHER = "http://10.100.0.3:8080"
  LIST_URL = "#{DISPATCHER}/api/v1/projects"
  SETTINGS_URL = "#{LIST_URL}/shop/settings"
  SETTINGS = { project: "shop", repository: "bitbucket.org/example/shop", folder: "apps/shop", base_branch: "develop",
               connection: "bitbucket-main", task_list: true, pr_gate: "record", orphaned: false,
               routes: [ { connection: "board", match: "Shop" } ] }.freeze

  setup do
    @acme = create(:organization, slug: "acme", dispatcher_url: DISPATCHER)
    @admin = create(:user)
    create(:organization_user, organization: @acme, user: @admin, role: :admin)
    @member = create(:user)
    create(:organization_user, organization: @acme, user: @member, role: :member)
    @shop = create(:project, organization: @acme, name: "Shop", slug: "shop", description: "The storefront")
  end

  test "an admin's update_project sets the PR gate, and keeps the other Factory settings and the routes" do
    stub_list(SETTINGS)
    stub_save

    answer = call_tool(:update_project, user: @admin, project: "shop", pr_gate: "enforce", description: "The shop")

    assert_not answer.error?, answer.text
    assert_equal "The shop", @shop.reload.description
    assert_requested(:put, SETTINGS_URL) do |request|
      body = JSON.parse(request.body)
      assert_equal({ "repository" => "bitbucket.org/example/shop", "folder" => "apps/shop", "base_branch" => "develop",
                     "connection" => "bitbucket-main", "pr_gate" => "enforce" }, body.except("task_list"))
      assert_equal true, body.fetch("task_list", true), "a save with no task list keeps it"
    end
  end

  test "a member's update_project of the PR gate is refused with no call to the Dispatcher" do
    calls = stub_request(:any, /:8080/)

    answer = call_tool(:update_project, user: @member, project: "shop", pr_gate: "enforce")

    assert_equal "Only an Organization admin can change a Project's settings.", answer.text
    assert_not_requested calls
  end

  test "update_project with a wrong value changes nothing, in Console and at the Dispatcher" do
    stub_list(SETTINGS)
    put = stub_save

    wrong_days = call_tool(:update_project, user: @admin, project: "shop", pr_gate: "enforce", log_retention_days: 0)
    assert wrong_days.error?
    assert_match "Log retention days", wrong_days.text

    assert_equal %w[enforce record], pr_gate_argument[:enum].sort

    assert_not_requested put
    assert_equal "The storefront", @shop.reload.description
  end

  test "update_project gives a clear error and changes nothing when the PR gate cannot be saved" do
    set = -> { call_tool(:update_project, user: @admin, project: "shop", pr_gate: "enforce", description: "The shop") }
    put = stub_save

    stub_list(SETTINGS.merge(project: "other"))
    answer = set.call
    assert answer.error?
    assert_match(/Factory settings/, answer.text, "a Project with no Factory settings")
    assert_not_requested put

    stub_list(SETTINGS)
    stub_request(:put, SETTINGS_URL).to_return(json({ error: "only an Admin of the Organization acme can do this" }, status: 403))
    answer = set.call
    assert answer.error?
    assert_match(/only an Admin of the Organization acme/i, answer.text, "the Dispatcher refuses the save")

    stub_request(:get, LIST_URL).to_raise(Errno::ECONNREFUSED)
    answer = set.call
    assert answer.error?
    assert_match(/could not connect to the Dispatcher/, answer.text, "the Dispatcher does not answer")

    @acme.update!(dispatcher_url: nil)
    answer = set.call
    assert answer.error?
    assert_match(/no Dispatcher URL/, answer.text, "no Dispatcher")

    assert_equal "The storefront", @shop.reload.description
  end

  test "get_project_setup gives a member the PR gate, and null with no error when there is none to read" do
    setup = lambda do
      answer = call_tool(:get_project_setup, user: @member, project: "shop")
      assert_not answer.error?, answer.text
      answer.json.tap { |json| assert json.key?("pr_gate"), "get_project_setup has no pr_gate" }["pr_gate"]
    end

    stub_list(SETTINGS.merge(pr_gate: "enforce"))
    assert_equal "enforce", setup.call
    stub_list(SETTINGS.except(:pr_gate))
    assert_nil setup.call, "an older Dispatcher"
    stub_list(SETTINGS.merge(project: "other"))
    assert_nil setup.call, "a Project with no Factory settings"
    stub_request(:get, LIST_URL).to_timeout
    assert_nil setup.call, "a Dispatcher that does not answer"
    stub_request(:get, LIST_URL).to_return(json({ error: "the token is not active" }, status: 503))
    assert_nil setup.call, "a Dispatcher that refuses the read"
    @acme.update!(dispatcher_url: nil)
    assert_nil setup.call, "no Dispatcher URL"
  end

  private

  def pr_gate_argument
    tool = listed_tools(user: @admin).find { |t| t[:name] == "update_project" }
    JSON.parse(tool.to_json, symbolize_names: true).dig(:inputSchema, :properties, :pr_gate) || flunk("update_project has no pr_gate")
  end

  def stub_list(*projects)
    stub_request(:get, LIST_URL).to_return(json({ projects: projects }))
  end

  def stub_save
    stub_request(:put, SETTINGS_URL).to_return(json(SETTINGS.merge(pr_gate: "enforce")))
  end

  def json(body, status: 200)
    { status: status, headers: { "Content-Type" => "application/json" }, body: body.to_json }
  end
end
