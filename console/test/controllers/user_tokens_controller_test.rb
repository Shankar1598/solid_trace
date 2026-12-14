# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class UserTokensControllerTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper

  DISPATCHER = "http://10.100.0.3:8080"
  TOKEN_URL = "#{DISPATCHER}/api/v1/me/forge-token".freeze
  SECRET = "ATATT3xFfGF0-ada-secret"
  CLAUDE_TOKEN_URL = "#{DISPATCHER}/api/v1/me/claude-token".freeze
  CLAUDE_SECRET = "sk-ant-oat01-ada-secret"

  setup do
    @organization = create(:organization, slug: "acme")
    @user = create(:user, name: "Ada Lovelace")
    create(:organization_user, organization: @organization, user: @user, role: :member)
    @organization.update!(dispatcher_url: DISPATCHER)
    sign_in_as(@user)
    stub_request(:get, CLAUDE_TOKEN_URL).to_return(answer)
  end

  def inertia
    { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }
  end

  def answer(status: 200, body: { set_at: nil })
    { status: status, headers: { "Content-Type" => "application/json" }, body: body.to_json }
  end

  def as?(request, user)
    token = Oauth::ConsoleToken.find_live(request.headers["Authorization"].to_s.delete_prefix("Bearer "))
    token && token.user == user && token.organization == @organization
  end

  def forge_token_prop(path = "/acme/settings/user")
    token_prop("forge_token", path)
  end

  def token_prop(kind, path = "/acme/settings/user")
    get path, headers: inertia
    assert_response :success
    assert_equal "Settings/User", response.parsed_body["component"]
    response.parsed_body.dig("props", kind)
  end

  test "the Personal Claude token sets, shows its date and clears at its own Dispatcher path, as the user" do
    stub_request(:get, TOKEN_URL).to_return(answer)
    stub_request(:get, CLAUDE_TOKEN_URL).to_return(answer(body: { set_at: "2026-12-14T10:00:00Z" }))
    stub_request(:put, CLAUDE_TOKEN_URL).with { |r| JSON.parse(r.body) == { "token" => CLAUDE_SECRET } }
      .to_return(answer(body: { set_at: "2026-12-14T10:00:00Z" }))
    stub_request(:delete, CLAUDE_TOKEN_URL).to_return(answer)

    put "/acme/settings/user/claude_token", params: { token: " #{CLAUDE_SECRET}\n", kind: "forge_token" }, as: :json,
      headers: inertia
    assert_redirected_to "/acme/settings/user"
    assert_equal "Personal Claude token set", flash[:notice]
    assert_requested(:put, CLAUDE_TOKEN_URL) { |request| as?(request, @user) }
    assert_not_requested :put, TOKEN_URL

    assert_equal({ "set_at" => "2026-12-14T10:00:00Z", "path" => "/acme/settings/user/claude_token", "error" => nil },
      token_prop("claude_token"))
    assert_equal({ "set_at" => nil, "path" => "/acme/settings/user/forge_token", "error" => nil }, forge_token_prop)
    assert_not_includes response.body, CLAUDE_SECRET

    delete "/acme/settings/user/claude_token", as: :json, headers: inertia
    assert_redirected_to "/acme/settings/user"
    assert_equal "Personal Claude token cleared", flash[:notice]
    assert_requested(:delete, CLAUDE_TOKEN_URL) { |request| as?(request, @user) }
    assert_not_requested :delete, TOKEN_URL
  end

  test "a Personal Claude token that is missing or refused shows why on its own form" do
    stub_request(:get, TOKEN_URL).to_return(answer)
    put "/acme/settings/user/claude_token", params: { token: " " }, as: :json, headers: inertia
    assert_equal({ "claude_token" => "Paste your Personal Claude token." }, inertia_errors)
    assert_not_requested :put, CLAUDE_TOKEN_URL

    stub_request(:put, CLAUDE_TOKEN_URL).to_return(answer(status: 400,
      body: { error: "a Personal Claude token is printable ASCII with no space: paste only the token that claude setup-token prints" }))
    put "/acme/settings/user/claude_token", params: { token: "Your token: x" }, as: :json, headers: inertia
    assert_match "paste only the token that claude setup-token prints", inertia_errors["claude_token"]
  end

  test "a set sends only the token to the Dispatcher as the user" do
    stub_request(:put, TOKEN_URL).with { |r| JSON.parse(r.body) == { "token" => SECRET } }
      .to_return(answer(body: { set_at: "2026-12-04T10:00:00Z" }))

    put "/acme/settings/user/forge_token", params: { token: " #{SECRET} " }, as: :json, headers: inertia

    assert_redirected_to "/acme/settings/user"
    assert_equal "Personal Bitbucket token set", flash[:notice]
    assert_requested(:put, TOKEN_URL) { |request| as?(request, @user) }
  end

  test "the page shows only when the token was set, never the token" do
    stub_request(:get, TOKEN_URL).to_return(answer(body: { set_at: "2026-12-04T10:00:00Z" }))

    prop = forge_token_prop

    assert_equal({ "set_at" => "2026-12-04T10:00:00Z", "path" => "/acme/settings/user/forge_token", "error" => nil }, prop)
    assert_requested(:get, TOKEN_URL) { |request| as?(request, @user) }
    assert_not_includes response.body, SECRET
  end

  test "the page has no Personal Bitbucket token part with no Organization or no Dispatcher, and says why the Dispatcher did not answer" do
    assert_nil forge_token_prop("/user_settings")

    stub_request(:get, TOKEN_URL).to_timeout
    assert_match "did not answer in time", forge_token_prop["error"]

    @organization.update!(dispatcher_url: "")
    assert_nil forge_token_prop
    put "/acme/settings/user/forge_token", params: { token: SECRET }, as: :json, headers: inertia
    assert_response :not_found
  end

  test "a Dispatcher that does not answer the first token's call gets no call for the second token" do
    stub_request(:get, TOKEN_URL).to_timeout
    stub_request(:get, CLAUDE_TOKEN_URL).to_return(answer(body: { set_at: "2026-12-14T10:00:00Z" }))

    get "/acme/settings/user", headers: inertia

    props = response.parsed_body["props"]
    assert_match "did not answer in time", props.dig("forge_token", "error")
    assert_equal props.dig("forge_token", "error"), props.dig("claude_token", "error")
    assert_equal "/acme/settings/user/claude_token", props.dig("claude_token", "path")
    assert_not_requested :get, CLAUDE_TOKEN_URL
  end

  test "a clear goes to the Dispatcher as the user: another person's token is out of reach" do
    other = create(:user)
    create(:organization_user, organization: @organization, user: other, role: :admin)
    stub_request(:delete, TOKEN_URL).to_return(answer)

    delete "/acme/settings/user/forge_token", params: { user_id: other.id }, as: :json, headers: inertia

    assert_redirected_to "/acme/settings/user"
    assert_equal "Personal Bitbucket token cleared", flash[:notice]
    assert_requested(:delete, TOKEN_URL) { |request| as?(request, @user) && !request.body.to_s.include?(other.id.to_s) }
  end

  test "a set with no token, or one that the Dispatcher refuses, shows why on the form" do
    stub_request(:get, TOKEN_URL).to_return(answer)
    put "/acme/settings/user/forge_token", params: { token: "  " }, as: :json, headers: inertia
    assert_redirected_to "/acme/settings/user"
    assert_equal({ "forge_token" => "Paste your Personal Bitbucket token." }, inertia_errors)
    assert_not_requested :put, TOKEN_URL

    stub_request(:put, TOKEN_URL).to_return(answer(status: 400, body: { error: "a Personal Bitbucket token is printable ASCII with no space" }))
    put "/acme/settings/user/forge_token", params: { token: "ATATT secret" }, as: :json, headers: inertia
    assert_equal({ "forge_token" => "A Personal Bitbucket token is printable ASCII with no space" }, inertia_errors)
  end

  test "a set when the Dispatcher does not answer shows why on the form, not a 500" do
    stub_request(:get, TOKEN_URL).to_return(answer)
    stub_request(:put, TOKEN_URL).to_timeout

    put "/acme/settings/user/forge_token", params: { token: SECRET }, as: :json, headers: inertia

    assert_redirected_to "/acme/settings/user"
    assert_match "did not answer in time", inertia_errors["forge_token"]
  end

  test "a clear that the Dispatcher refuses, or that it does not answer, shows why on the form, not a 500" do
    stub_request(:get, TOKEN_URL).to_return(answer(body: { set_at: "2026-12-04T10:00:00Z" }))
    stub_request(:delete, TOKEN_URL).to_return(answer(status: 409, body: { error: "the token is in use" }))

    delete "/acme/settings/user/forge_token", as: :json, headers: inertia

    assert_redirected_to "/acme/settings/user"
    assert_nil flash[:notice]
    assert_equal({ "forge_token" => "The token is in use" }, inertia_errors)

    stub_request(:delete, TOKEN_URL).to_timeout
    delete "/acme/settings/user/forge_token", as: :json, headers: inertia

    assert_redirected_to "/acme/settings/user"
    assert_match "did not answer in time", inertia_errors["forge_token"]
  end

  test "someone outside the Organization gets 404 with no call" do
    sign_in_as(create(:user))

    put "/acme/settings/user/forge_token", params: { token: SECRET }, as: :json, headers: inertia
    assert_response :not_found
    delete "/acme/settings/user/forge_token", as: :json, headers: inertia
    assert_response :not_found
    assert_not_requested :any, TOKEN_URL
  end

  private

  def inertia_errors
    get "/acme/settings/user", headers: inertia
    response.parsed_body.dig("props", "errors")
  end
end
