# frozen_string_literal: true

require "test_helper"

class SlugRedirectsTest < ActionDispatch::IntegrationTest
  ID = "11111111-2222-3333-4444-555555555555"

  test "an old Evidence link goes to the Artifact page of its Organization" do
    get "/acme/evidence/#{ID}"

    assert_response :moved_permanently
    assert_equal "http://www.example.com/acme/artifacts/#{ID}", response.location
  end

  test "an old Evidence link with an encoded host as its slug does not leave the host" do
    get "/%2Fevil%2Ecom/evidence/#{ID}"

    assert_not_equal "evil.com", URI(response.location.to_s).host if response.redirect?
    assert_response :not_found
  end

  test "the settings link is the Get started page, not a redirect to the Organization settings" do
    get "/acme/settings"

    assert_not_equal "http://www.example.com/acme/settings/organization", response.location
  end

  test "an old Capture setup link goes to Get started, which has the setup command" do
    [ "/acme/settings/agent_sessions/setup", "/acme/settings/agent_sessions/setup?x=1" ].each do |path|
      get path

      assert_response :moved_permanently
      assert_equal "http://www.example.com/acme/settings", response.location, path
    end
  end

  test "an old API tokens & MCP link goes to the MCP step of Get started" do
    get "/acme/settings/api_tokens"

    assert_response :moved_permanently
    assert_equal "http://www.example.com/acme/settings#mcp", response.location
  end

  test "the settings link with an encoded host as its slug does not leave the host" do
    get "/%2Fevil%2Ecom/settings"

    assert_not_equal "evil.com", URI(response.location.to_s).host if response.redirect?
    assert_response :not_found
  end
end
