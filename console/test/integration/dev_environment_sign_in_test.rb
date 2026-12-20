# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class DevEnvironmentSignInTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper

  DISPATCHER = "http://10.100.0.3:8080"
  SIGN_IN_URL = "#{DISPATCHER}/api/v1/me/sign-in-token".freeze
  SIGN_IN_SCOPES = [ "sessions:write", "mcp", "tokens:create" ].freeze
  PATH = "/acme/settings/user/dev_environment_sign_in"

  setup do
    @acme = create(:organization, name: "Acme", slug: "acme", dispatcher_url: DISPATCHER)
    @member = create(:user, name: "Mo", email: "mo@example.com")
    create(:organization_user, organization: @acme, user: @member, role: :member)
    sign_in_as(@member)
    stub_request(:get, %r{\A#{DISPATCHER}/api/v1/me/}).to_return(answer(body: { set_at: nil }))
  end

  test "on makes a sign-in token of the member and sends only its secret to the Dispatcher, as the member" do
    sent = nil
    stub_request(:put, SIGN_IN_URL).with { |r| sent = JSON.parse(r.body) }.to_return(answer(body: { set_at: "x" }))

    put PATH, headers: inertia
    assert_redirected_to "/acme/settings"

    token = @member.api_tokens.sole
    assert_equal SIGN_IN_SCOPES, token.scopes
    assert_equal [ @acme, nil, nil ], [ token.organization, token.expires_at, token.parent ]
    assert token.sign_in?
    assert_not token.dispatcher?
    assert_equal [ "token" ], sent.keys
    assert_equal token, ApiToken.find_by_secret(sent["token"])
    assert_requested(:put, SIGN_IN_URL) { |request| as?(request, @member) }
    assert_equal token.created_at.iso8601, sign_in_prop["on_since"]
    assert_not_includes response.body, sent["token"]

    put PATH, headers: inertia
    assert_equal [ token ], @member.api_tokens.reload.to_a
    assert_requested :put, SIGN_IN_URL, times: 1
  end

  test "a token that the Dispatcher does not take is revoked at once and its copy cleared, and the page says why" do
    stub_request(:put, SIGN_IN_URL).to_return(answer(status: 503, body: { error: "the Dispatcher is busy" }))
    stub_request(:delete, SIGN_IN_URL).to_timeout

    put PATH, headers: inertia

    assert_redirected_to "/acme/settings"
    assert_empty @member.api_tokens.reload
    assert_requested :delete, SIGN_IN_URL, times: 1
    assert_equal({ "dev_environment_sign_in" => "The Dispatcher is busy" }, inertia_errors)
    assert_nil sign_in_prop["on_since"]
  end

  test "a token that Console did not send is On for 15 minutes, while its PUT can run, then Off, and On replaces it" do
    undelivered, = ApiToken.issue_sign_in!(user: @member, organization: @acme)
    stub_request(:put, SIGN_IN_URL).to_return(answer(body: { set_at: "x" }))

    travel 14.minutes
    assert_equal undelivered.created_at.iso8601, sign_in_prop["on_since"]
    put PATH, headers: inertia
    assert_not_requested :put, SIGN_IN_URL

    travel 2.minutes
    assert_nil sign_in_prop["on_since"]
    put PATH, headers: inertia
    token = @member.api_tokens.sole
    assert_not_equal undelivered, token
    assert_equal token.created_at.iso8601, sign_in_prop["on_since"]
  end

  test "off revokes the sign-in token and each of its child tokens, then clears the Dispatcher's copy" do
    _, secret = switch_on
    _, child = make_child(secret)
    stub_request(:delete, SIGN_IN_URL).to_return(answer(body: { set_at: nil }))

    delete PATH, headers: inertia

    assert_redirected_to "/acme/settings"
    assert_empty ApiToken.all
    assert_nil BearerToken.authenticate(child)
    assert_requested(:delete, SIGN_IN_URL) { |request| as?(request, @member) }
    assert_nil sign_in_prop["on_since"]
  end

  test "off keeps the choice, so the default job does not turn it on again, and on clears the choice" do
    switch_on
    stub_request(:delete, SIGN_IN_URL).to_return(answer(body: { set_at: nil }))

    freeze_time do
      delete PATH, headers: inertia
      assert_equal Time.current, membership.dev_environment_sign_in_off_at
    end
    DevEnvironmentSignInDefaultJob.perform_now
    assert_empty ApiToken.all
    assert_requested :put, SIGN_IN_URL, times: 1

    put PATH, headers: inertia
    assert_nil membership.dev_environment_sign_in_off_at
    assert @member.api_tokens.sole.sign_in?
  end

  test "off revokes the token and keeps the choice also when the Dispatcher does not answer" do
    switch_on
    stub_request(:delete, SIGN_IN_URL).to_timeout

    delete PATH, headers: inertia

    assert_empty ApiToken.all
    assert_not_nil membership.dev_environment_sign_in_off_at
    assert_match(/revoked, but the Dispatcher did not clear its copy/, inertia_errors["dev_environment_sign_in"])
  end

  test "a child of the sign-in token has sessions:write and mcp with no Agent session list, and acts as the member" do
    parent, secret = switch_on
    expires_at = 3.hours.from_now.change(usec: 0)

    made, child = make_child(secret, expires_at: expires_at)

    assert_equal [ "sessions:write", "mcp" ], made["scopes"]
    assert_equal({}, made["limits"])
    bearer = BearerToken.authenticate(child)
    assert_equal [ @member, @acme, parent ], [ bearer.user, bearer.organization, bearer.api_token.parent ]
    assert_equal expires_at, bearer.api_token.expires_at
  end

  test "a child of the sign-in token gets no other scope, no tokens:create and no limit" do
    _, secret = switch_on

    [ [ "mcp:read" ], [ "sessions:read" ], [ "factory" ], [ "tokens:create" ], [ "run_events:write" ] ].each do |scopes|
      refused_child(secret, scopes: scopes, agent_session_ids: [ "0f8a5c1e-1b2c-4d3e-8f90-123456789abc" ])
      assert errors["scopes"].present?, scopes.inspect
    end
    refused_child(secret, scopes: [ "mcp" ], expires_at: nil)
    assert errors["expires_at"].present?
  end

  test "a member cannot make the sign-in token or the Dispatcher's token on the API tokens page" do
    [ SIGN_IN_SCOPES, SIGN_IN_SCOPES.reverse, [ "run_events:write", "issues:comment", "tokens:create", "mcp:read" ] ].each do |scopes|
      assert_no_difference -> { ApiToken.count } do
        post api_tokens_url, params: { api_token: { name: "Mine", scopes: scopes, organization_id: @acme.id } }, as: :json
      end
      assert_response :unprocessable_content
      assert_match "tokens:create", response.parsed_body.dig("errors", "scopes").join, scopes.inspect
    end
  end

  test "a sign-in token and its child are not the Dispatcher's token for Issue comments, introspection or the token list" do
    parent, secret = switch_on
    _, child = make_child(secret)
    _, caller = ApiToken.issue!(user: create(:user), name: "Service")

    post oauth_introspect_url, params: { token: child }, headers: { "Authorization" => "Bearer #{caller}" }
    assert_equal({ "id" => parent.id, "name" => ApiToken::SIGN_IN_NAME, "dispatcher" => false },
                 response.parsed_body["parent"])

    listed = ApiTokenSerializer.new(parent).as_json
    assert_equal false, listed[:dispatcher]
    assert_not listed.key?(:children)

    [ secret, child ].each do |token|
      post issue_comments_api_url, params: { project: "shop", issue: 1, body: "The cause.", run_id: "r1" },
                                   headers: { "Authorization" => "Bearer #{token}" }, as: :json
      assert_response :forbidden
    end
  end

  test "an Organization with no Dispatcher has no switch, and refuses an on and an off with no token" do
    @acme.update!(dispatcher_url: nil)

    assert_nil sign_in_prop

    assert_no_difference -> { ApiToken.count } do
      put PATH, headers: inertia
      assert_response :not_found
      delete PATH, headers: inertia
      assert_response :not_found
    end
    assert_not_requested :any, /#{DISPATCHER}/
  end

  test "only the switch makes a sign-in token" do
    error = assert_raises(ActiveRecord::RecordInvalid) do
      ApiToken.issue!(user: @member, name: "Mine", scopes: SIGN_IN_SCOPES, organization_id: @acme.id)
    end
    assert_match "tokens:create", error.message
    token, = ApiToken.issue_sign_in!(user: @member, organization: @acme)
    assert token.reload.sign_in?
    assert_equal [ token ], ApiToken.sign_ins.to_a
    assert_not ApiToken.new(scopes: SIGN_IN_SCOPES.reverse).sign_in?, "the rule of ApiToken.sign_ins: these scopes, in order"
  end

  test "a revoke of the sign-in token on the API tokens page turns the switch off, so the default job does not turn it on again" do
    token, = switch_on
    stub_request(:delete, SIGN_IN_URL).to_return(answer(body: { set_at: nil }))

    delete api_token_url(token)

    assert_empty ApiToken.all
    assert_not_nil membership.dev_environment_sign_in_off_at
    assert_requested(:delete, SIGN_IN_URL) { |request| as?(request, @member) }
    assert_match "Sign in my Dev environments is now off", flash[:notice]
    DevEnvironmentSignInDefaultJob.perform_now
    assert_empty ApiToken.all
  end

  test "a revoke of the sign-in token on the API tokens page says when the Dispatcher did not clear its copy" do
    token, = switch_on
    stub_request(:delete, SIGN_IN_URL).to_timeout

    delete api_token_url(token)

    assert_empty ApiToken.all
    assert_not_nil membership.dev_environment_sign_in_off_at
    assert_match "The Dispatcher did not clear its copy of the token", flash[:alert]
  end

  private

  def membership
    @acme.organization_users.find_by!(user: @member)
  end

  def switch_on
    secret = nil
    stub_request(:put, SIGN_IN_URL).with { |r| secret = JSON.parse(r.body)["token"] }
      .to_return(answer(body: { set_at: "x" }))
    put PATH, headers: inertia
    [ @member.api_tokens.sole, secret ]
  end

  def make_child(secret, expires_at: 3.hours.from_now)
    post child_tokens_url, params: { name: "Dev environment", scopes: [ "sessions:write", "mcp" ],
                                     expires_at: expires_at.iso8601 },
                           headers: { "Authorization" => "Bearer #{secret}" }, as: :json
    assert_response :created
    [ response.parsed_body["api_token"], response.parsed_body["secret"] ]
  end

  def refused_child(secret, **fields)
    assert_no_difference -> { ApiToken.count } do
      post child_tokens_url, params: { name: "Dev environment", expires_at: 1.hour.from_now.iso8601, **fields },
                             headers: { "Authorization" => "Bearer #{secret}" }, as: :json
    end
    assert_response :unprocessable_content
  end

  def errors
    response.parsed_body["errors"]
  end

  def sign_in_prop
    get "/acme/settings", headers: inertia
    assert_response :success
    assert_equal "Settings/GetStarted", response.parsed_body["component"]
    response.parsed_body.dig("props", "dev_environments", "sign_in")
  end

  def inertia_errors
    get "/acme/settings", headers: inertia
    assert_response :success
    response.parsed_body.dig("props", "errors")
  end

  def inertia
    { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }
  end

  def answer(status: 200, body: {})
    { status: status, headers: { "Content-Type" => "application/json" }, body: body.to_json }
  end

  def as?(request, user)
    token = Oauth::ConsoleToken.find_live(request.headers["Authorization"].to_s.delete_prefix("Bearer "))
    token && token.user == user && token.organization == @acme
  end
end
