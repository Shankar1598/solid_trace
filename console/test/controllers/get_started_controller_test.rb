# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class GetStartedControllerTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper
  include PasskeyTestHelper
  include OauthTestHelper

  DISPATCHER = "http://10.100.0.3:8080"
  TOKEN_URL = "#{DISPATCHER}/api/v1/me/forge-token".freeze
  RELEASE = "https://github.com/Shankar1598/solid_trace/releases/download/v0.19.0"
  MCP_KEYS = %w[api_tokens scopes organizations projects dispatcher mcp_url browser_sign_in_note].freeze

  setup do
    @acme = create(:organization, name: "Acme", slug: "acme")
    @admin = create(:user, name: "Ada")
    create(:organization_user, organization: @acme, user: @admin, role: :admin)
    @member = create(:user, name: "Mo")
    create(:organization_user, organization: @acme, user: @member, role: :member)
    @version = Rails.application.config.x.solidtrace_version
    Rails.application.config.x.solidtrace_version = "v0.19.0"
    travel_to Time.utc(2026, 12, 20, 12, 0, 0)
  end

  teardown do
    Rails.application.config.x.solidtrace_version = @version
  end

  test "Settings opens on Get started for a member and for an admin" do
    [ @member, @admin ].each do |person|
      sign_in_as(person)

      get "/acme/settings", headers: inertia

      assert_response :success
      assert_equal "Settings/GetStarted", response.parsed_body["component"], "for #{person.name}"
      delete session_url
    end
  end

  test "someone outside the Organization gets 404" do
    sign_in_as(create(:user))

    get "/acme/settings", headers: inertia

    assert_response :not_found
  end

  test "step 1 gives the one setup command, and Trouble? gives the install prompt and the manual steps" do
    InstanceSetting.current.update!(console_url: "https://solidtrace.example.com")
    sign_in_as(@member)

    machine = page["machine"]

    assert_includes machine["setup_command"], "setup-claude-code.sh"
    assert_includes machine["setup_command"], "SOLIDTRACE_VERSION=v0.19.0"
    assert_includes machine["setup_command"], "SOLIDTRACE_CONSOLE_URL=https://solidtrace.example.com"
    trouble = machine["trouble"]
    assert_match "Set up SolidTrace capture for Claude Code on this machine", trouble["install_prompt"]
    assert_equal "curl -fsSL #{RELEASE}/install.sh | sh", trouble["install_command"]
    assert_equal "solidtrace login https://solidtrace.example.com", trouble["login_command"]
    assert_equal "solidtrace capture status", trouble["status_command"]
    assert_predicate trouble["plugin_commands"], :present?
    assert_predicate trouble["plugin_check_command"], :present?
  end

  test "step 1's check waits for EventStore after the page shows, and asks for this person's own Agent sessions of the last 30 days" do
    project = turn_on
    sent = nil
    stub_request(:post, "#{EventStore.base_url}/api/#{project.id}/agent-sessions")
      .with { |request| sent = JSON.parse(request.body) }
      .to_return(sessions([ row(user_id: @member.id) ]))
    sign_in_as(@member)

    page
    assert_includes deferred, "machine_done"
    assert_not_requested :post, %r{/agent-sessions\z}

    assert_equal true, partial("machine_done")
    assert_equal @member.id, sent["user_id"]
    assert_equal "none", sent["run"], "the Agent sessions of Runs do not count"
    assert_in_delta 30.days.ago.to_f, Time.iso8601(sent["from"]).to_f, 1.day.to_f
  end

  test "step 1 is not done with no upload of this person, or with capture off, and is unknown when EventStore does not answer" do
    sign_in_as(@member)
    assert_equal false, partial("machine_done"), "capture off: no Agent Project"
    assert_not_requested :post, %r{/agent-sessions\z}

    project = turn_on
    url = "#{EventStore.base_url}/api/#{project.id}/agent-sessions"
    stub_request(:post, url).to_return(sessions([]))
    assert_equal false, partial("machine_done")

    stub_request(:post, url).to_return(sessions([ row(user_id: @member.id, run_id: "run_42") ]))
    assert_equal false, partial("machine_done"), "a Run's Agent session is not this machine's upload"

    stub_request(:post, url).to_return(sessions([ row(user_id: @admin.id) ]))
    assert_equal false, partial("machine_done"), "another person's upload"

    stub_request(:post, url).to_timeout
    assert_nil partial("machine_done")
  end

  test "the deferred props are the check of step 1 and the token of step 2, in two groups" do
    @acme.update!(dispatcher_url: DISPATCHER)
    turn_on
    sign_in_as(@member)

    page

    assert_equal({ "machine" => [ "machine_done" ], "forge_token" => [ "forge_token" ] }, response.parsed_body["deferredProps"])
  end

  test "step 2 is not there when the factory is off" do
    sign_in_as(@member)

    assert_nil page["dev_environments"]
    assert_nil partial("forge_token")
    assert_not_requested :any, %r{\A#{DISPATCHER}}
  end

  test "step 2 has the sign-in switch at once, and the token's state after the page shows, with no secret" do
    @acme.update!(dispatcher_url: DISPATCHER)
    stub_request(:get, TOKEN_URL).to_return(answer(body: { set_at: "2026-12-04T10:00:00Z" }))
    sign_in_as(@member)

    steps = page
    assert_equal({ "on_since" => nil, "path" => "/acme/settings/user/dev_environment_sign_in" },
      steps.dig("dev_environments", "sign_in"))
    assert_includes deferred, "forge_token"
    assert_not_requested :get, TOKEN_URL

    assert_equal({ "set_at" => "2026-12-04T10:00:00Z", "path" => "/acme/settings/user/forge_token", "error" => nil },
      partial("forge_token"))
    assert_requested :get, TOKEN_URL, times: 1
  end

  test "step 2 shows no set token, and says why when the Dispatcher does not answer" do
    @acme.update!(dispatcher_url: DISPATCHER)
    sign_in_as(@member)

    stub_request(:get, TOKEN_URL).to_return(answer(body: { set_at: nil }))
    assert_nil partial("forge_token")["set_at"]

    stub_request(:get, TOKEN_URL).to_timeout
    token = partial("forge_token")
    assert_nil token["set_at"]
    assert_match "did not answer in time", token["error"]
  end

  test "step 3 has the content of the old API tokens & MCP page" do
    mine, = ApiToken.issue!(user: @member, name: "Laptop")
    sign_in_as(@member)

    mcp = page["mcp"]

    assert_empty MCP_KEYS - mcp.keys
    assert_equal [ mine.id ], mcp["api_tokens"].map { |token| token["id"] }
    assert_equal "http://www.example.com/mcp", mcp["mcp_url"]
    assert_includes mcp["scopes"].map { |scope| scope["name"] }, "mcp"
  end

  test "step 3 is done with an API token of the mcp scope, not with a token of other scopes or a dev environment sign-in" do
    @acme.update!(dispatcher_url: DISPATCHER)
    stub_request(:get, %r{\A#{DISPATCHER}/api/v1/me/}).to_return(answer(body: { set_at: nil }))
    sign_in_as(@member)
    assert_equal false, page.dig("mcp", "done")

    ApiToken.issue!(user: @member, name: "Logs only", scopes: [ "sessions:download" ], organization_id: @acme.id)
    ApiToken.issue_sign_in!(user: @member, organization: @acme)
    assert_equal false, page.dig("mcp", "done")

    expired, = ApiToken.issue!(user: @member, name: "Old", scopes: [ "mcp" ], organization_id: @acme.id)
    expired.update_column(:expires_at, 1.day.ago)
    assert_equal false, page.dig("mcp", "done")

    ApiToken.issue!(user: @member, name: "Claude Code", scopes: [ "mcp" ], organization_id: @acme.id)
    assert_equal true, page.dig("mcp", "done")
  end

  test "step 3 is done with a Signed-in client of the mcp scope in this Organization" do
    open_console_at
    @user = @member
    access_token(organization: @acme)

    assert_equal true, page.dig("mcp", "done")
  end

  test "step 3 is not done with an API token of the mcp scope in another Organization" do
    other = join_other_organization(@member)
    ApiToken.issue!(user: @member, name: "Other Claude Code", scopes: [ "mcp" ], organization_id: other.id)
    sign_in_as(@member)

    assert_equal false, page.dig("mcp", "done")
  end

  test "step 3 is done with an API token of no scopes and no Organization, which counts as mcp for every Organization" do
    ApiToken.issue!(user: @member, name: "Any Organization")
    sign_in_as(@member)

    assert_equal true, page.dig("mcp", "done")
  end

  test "step 3 is not done with a Signed-in client of the mcp scope in another Organization" do
    other = join_other_organization(@member)
    open_console_at
    @user = @member
    access_token(organization: other)

    assert_equal false, page.dig("mcp", "done")
  end

  test "the top line lists the captured repositories" do
    turn_on([ "github.com/acme/shop", "github.com/acme/*" ])
    sign_in_as(@member)

    recording = page["recording"]

    assert_equal true, recording["on"]
    assert_equal [ "github.com/acme/shop", "github.com/acme/*" ], recording["repositories"]
  end

  test "with capture off, a member can not turn it on, and an admin gets the way to Agent sessions" do
    sign_in_as(@member)
    recording = page["recording"]
    assert_equal false, recording["on"]
    assert_equal [], recording["repositories"]
    assert_equal false, recording["can_turn_on"]
    delete session_url

    sign_in_as(@admin)
    recording = page["recording"]
    assert_equal true, recording["can_turn_on"]
    assert_equal "/acme/settings/agent_sessions", recording["agent_sessions_path"]
  end

  private

  def inertia
    { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }
  end

  def page
    get "/acme/settings", headers: inertia
    assert_response :success
    assert_equal "Settings/GetStarted", response.parsed_body["component"]
    response.parsed_body["props"]
  end

  def deferred
    (response.parsed_body["deferredProps"] || {}).values.flatten
  end

  def partial(name)
    get "/acme/settings", headers: inertia.merge("X-Inertia-Partial-Component" => "Settings/GetStarted",
      "X-Inertia-Partial-Data" => name)
    assert_response :success
    assert_equal "Settings/GetStarted", response.parsed_body["component"]
    response.parsed_body.dig("props", name)
  end

  def join_other_organization(user)
    other = create(:organization, name: "Beta", slug: "beta")
    create(:organization_user, organization: other, user: user, role: :member)
    other
  end

  def turn_on(entries = [ "github.com/acme/shop" ])
    AgentSessionsSettings.turn_on(organization: @acme, user: @admin, entries: entries, confirmed: true).project
  end

  def row(user_id:, run_id: "")
    { id: "6f1c0a52-8f8e-4a57-9a10-3f0c2b9d7e11", first: "2026-12-19T11:00:00Z", last: "2026-12-19T11:00:06Z",
      user_id: user_id, harness: "claude-code", repository: "github.com/acme/shop", folder: "", run_id: run_id,
      project: "", parent_session_id: "", model: "claude-opus-5-5", input_tokens: 10, output_tokens: 50,
      cache_read_tokens: 0, cache_write_tokens: 0, cost_usd: 0.001, person_messages: 1, turns: 1, tool_calls: 1,
      subagents: 0, flags: [] }
  end

  def sessions(rows)
    { status: 200, headers: { "Content-Type" => "application/json" },
      body: { agent_sessions: rows, totals: { agent_sessions: rows.size }, more: false, repositories: [], projects: [] }.to_json }
  end

  def answer(status: 200, body: {})
    { status: status, headers: { "Content-Type" => "application/json" }, body: body.to_json }
  end
end
