# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

# API tokens & MCP, Capture setup and the token cards of Account moved to
# Settings → Get started. The texts that send a person there name it.
class MovedPageNamesTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper

  DISPATCHER = "http://10.100.0.3:8080"
  GET_STARTED = "Settings → Get started"

  setup do
    @acme = create(:organization, name: "Acme", slug: "acme")
    @user = create(:user, name: "Ada")
    create(:organization_user, organization: @acme, user: @user, role: :admin)
  end

  test "the MCP server's refusal with no token says where to make one" do
    post mcp_url, params: { jsonrpc: "2.0", id: 1, method: "tools/list" }.to_json,
      headers: { "Content-Type" => "application/json", "Accept" => "application/json, text/event-stream" }

    assert_response :unauthorized
    assert_moved response.parsed_body["error"]
  end

  test "introspection with no API token of the caller says where to make one" do
    post oauth_introspect_url, params: { token: "stc_x" }

    assert_response :unauthorized
    assert_moved response.parsed_body["error_description"]
  end

  test "a child token request with an unknown Dispatcher's token says where an Admin makes one" do
    post child_tokens_url, params: { name: "Dev environment" }, headers: { "Authorization" => "Bearer st_unknown" }, as: :json

    assert_response :unauthorized
    assert_moved response.parsed_body["error_description"]
  end

  test "OAuth off says to use an API token from Get started" do
    post oauth_token_url, params: { grant_type: "authorization_code", code: "x" }

    assert_moved response.parsed_body["error_description"]
  end

  test "a sign-in token that the switch did not make is refused, with where the switch is" do
    token = ApiToken.new(user: @user, organization: @acme, name: "Not the switch", scopes: Oauth::Scopes::SIGN_IN)

    assert_not token.valid?
    assert_moved token.errors[:scopes].join(" ")
  end

  test "revoking the Dev environment sign-in token says where to turn the switch on again" do
    @acme.update!(dispatcher_url: DISPATCHER)
    stub_request(:delete, "#{DISPATCHER}/api/v1/me/sign-in-token")
      .to_return(status: 200, headers: { "Content-Type" => "application/json" }, body: { set_at: nil }.to_json)
    token, = ApiToken.issue_sign_in!(user: @user, organization: @acme)
    sign_in_as(@user)

    delete api_token_url(token)

    assert_moved flash[:notice]
  end

  private

  def assert_moved(text)
    assert_includes text.to_s, GET_STARTED
    assert_not_includes text.to_s, "API tokens & MCP"
    assert_not_includes text.to_s, "Settings → Account"
  end
end
