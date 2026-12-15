# frozen_string_literal: true

require "test_helper"

class SettingsApiTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper

  setup do
    @acme = create(:organization, name: "Acme", slug: "acme")
    @beta = create(:organization, name: "Beta", slug: "beta")
    @admin = create(:user, name: "Ada", email: "ada@example.com")
    create(:organization_user, organization: @acme, user: @admin, role: :admin)
    @member = create(:user, name: "Bob", email: "bob@example.com")
    create(:organization_user, organization: @acme, user: @member, role: :member)
    @root = create(:user, name: "Grace", email: "grace@example.com", instance_admin: true)
    create(:organization_user, organization: @acme, user: @root, role: :admin)
  end

  def token_of(user, scopes: [ "factory" ], organization: @acme)
    ApiToken.issue!(user: user, name: "CLI", scopes: scopes, organization_id: organization.id, expires_at: 1.day.from_now).last
  end

  def call_settings(operation, token, body = {})
    post "/api/settings/#{operation}", params: body.to_json,
      headers: { "Content-Type" => "application/json", "Authorization" => ("Bearer #{token}" if token) }.compact
  end

  def answer
    response.parsed_body
  end

  test "the factory scope lists the settings of the token's Organization, as list_settings does" do
    call_settings("list", token_of(@admin), scope: "organization")

    assert_response :ok
    assert_equal false, answer["error"]
    rows = JSON.parse(answer["text"].split("\nConsole: ").first)["settings"]
    assert_equal "organization.name", rows.first["key"]
  end

  test "an update changes the setting, and a secret is never answered" do
    call_settings("update", token_of(@admin), key: "organization.name", value: "Acme Inc")
    assert_equal false, answer["error"], answer["text"]
    assert_equal "Acme Inc", @acme.reload.name

    call_settings("update", token_of(@admin), key: "agent_sessions.captured_repositories", value: [ "github.com/acme/shop" ], confirmed: true)
    call_settings("update", token_of(@admin), key: "agent_sessions.github_token", value: "ghp_supersecret")
    assert_equal false, answer["error"], answer["text"]
    assert_not_includes response.body, "ghp_supersecret"
    assert_equal "ghp_supersecret", @acme.reload.agent_project.github_token
  end

  test "a refusal is an answer with error true and the tool's text, not an HTTP error" do
    call_settings("update", token_of(@member), key: "organization.name", value: "Evil")

    assert_response :ok
    assert_equal [ true, "Only an Organization admin can change organization.name." ], answer.values_at("error", "text")
  end

  test "an instance admin's API token or Console token does not reach the install's settings through the endpoint" do
    [ token_of(@root), Oauth::ConsoleToken.issue(user: @root, organization: @acme) ].each do |token|
      call_settings("update", token, key: "instance.logs_read_threads", value: 6)

      assert_equal true, answer["error"]
      assert_equal "No setting instance.logs_read_threads. list_settings lists them.", answer["text"]
    end
    assert_equal 0, InstanceSetting.current.logs_read_threads
  end

  test "a body key that names the tool's context does not replace it" do
    call_settings("list", token_of(@admin), server_context: { user: nil }, scope: "organization")

    assert_response :ok
    assert_equal false, answer["error"], answer["text"]
  end

  test "a token for another Organization acts in its own" do
    create(:organization_user, organization: @beta, user: @admin, role: :member)

    call_settings("update", token_of(@admin, organization: @beta), key: "organization.name", value: "Evil")

    assert_equal true, answer["error"]
    assert_equal "Beta", @beta.reload.name
  end

  test "a token without the factory scope, or no token, is refused" do
    call_settings("list", token_of(@admin, scopes: [ "mcp" ]))
    assert_response :forbidden
    assert_equal "insufficient_scope", answer["error"]

    call_settings("list", nil)
    assert_response :unauthorized

    call_settings("list", "st_nope")
    assert_response :unauthorized
  end

  test "an unknown operation and a body that is no JSON object are refused" do
    call_settings("drop", token_of(@admin))
    assert_response :not_found

    post "/api/settings/list", params: "[1]", headers: { "Content-Type" => "application/json", "Authorization" => "Bearer #{token_of(@admin)}" }
    assert_response :bad_request

    post "/api/settings/list", params: "{", headers: { "Content-Type" => "text/plain", "Authorization" => "Bearer #{token_of(@admin)}" }
    assert_response :bad_request
  end

  test "history, snippets and the test email run their tools" do
    call_settings("snippets", token_of(@member), kind: "managed_settings")
    assert_equal false, answer["error"], answer["text"]

    call_settings("history", token_of(@member))
    assert_equal [], JSON.parse(answer["text"].split("\nConsole: ").first)["confirmations"]

    InstanceSetting.current.update!(smtp_address: "smtp.example.com", mail_from: "alerts@example.com")
    ActionMailer::Base.deliveries.clear
    call_settings("test_email", token_of(@root), to: "grace@example.com")
    assert_equal false, answer["error"], answer["text"]
  end

  test "the Console token of the Factory, which has the factory scope, is accepted for a member's own calls" do
    secret = Oauth::ConsoleToken.issue(user: @admin, organization: @acme)

    call_settings("update", secret, key: "organization.name", value: "From Console")

    assert_equal false, answer["error"], answer["text"]
    assert_equal "From Console", @acme.reload.name
  end
end
