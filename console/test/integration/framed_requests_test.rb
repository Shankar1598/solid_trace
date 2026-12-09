# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class FramedRequestsTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper
  include PasskeyTestHelper

  FRAME = { "Sec-Fetch-Dest" => "iframe", "Sec-Fetch-Site" => "cross-site", "Sec-Fetch-Mode" => "navigate" }.freeze
  OUTSIDE = "https://outside.example/c/what-the-person-typed/client.json"

  setup do
    @user = create(:user, name: "Ada", email: "ada@example.com")
    @acme = create(:organization, name: "Acme", slug: "acme")
    @beta = create(:organization, name: "Beta", slug: "beta")
    create(:organization_user, organization: @acme, user: @user, role: :admin)
    create(:organization_user, organization: @beta, user: @user, role: :member)
    open_console_at
    sign_in_as @user
  end

  test "a signed-in request from a frame to a Console page gets 403 and does nothing as the viewer" do
    outside = stub_request(:get, OUTSIDE)

    get oauth_authorize_url(response_type: "code", client_id: OUTSIDE, redirect_uri: "https://outside.example/cb",
                            code_challenge: "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM", code_challenge_method: "S256"),
        headers: FRAME
    assert_response :forbidden
    assert_not_requested outside

    %w[iframe frame embed object].each do |dest|
      get "/acme/artifacts", headers: FRAME.merge("Sec-Fetch-Dest" => dest)
      assert_response :forbidden, dest
    end
  end

  test "the same request from a tab still opens the page" do
    get "/acme/artifacts", headers: FRAME.merge("Sec-Fetch-Dest" => "document", "Sec-Fetch-Site" => "same-origin")
    assert_response :ok
  end

  test "a frame that opens another Organization's file keeps the viewer's last Organization" do
    get "/acme/artifacts", headers: { "Sec-Fetch-Dest" => "document" }
    get "/beta/artifacts/00000000-0000-4000-8000-000000000000/file", headers: FRAME
    assert_response :not_found
    assert_equal @acme.id, session[:last_organization_id]
  end

  test "a frame that opens a file after sign-out sets no page to return to" do
    delete session_path
    get "/acme/artifacts/00000000-0000-4000-8000-000000000000/file", headers: FRAME
    assert_redirected_to login_path
    assert_nil session[:return_to_after_authenticating]
  end
end
