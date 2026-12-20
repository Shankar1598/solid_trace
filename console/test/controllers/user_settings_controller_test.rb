# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class UserSettingsControllerTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper

  setup do
    @organization = create(:organization)
    @user = create(:user, name: "Ada")
    @organization.users << @user

    sign_in_as(@user)
  end

  test "the profile form saves the name from User settings" do
    put user_settings_url, params: { user: { name: "Ada Lovelace", email: @user.email } }, as: :json, headers: inertia

    assert_redirected_to user_settings_path
    assert_equal "Ada Lovelace", @user.reload.name
  end

  test "the profile form saves the name from the Organization's User settings" do
    put user_path(org_slug: @organization.slug), params: { user: { name: "Ada Lovelace", email: @user.email } }, as: :json, headers: inertia

    assert_redirected_to user_path(org_slug: @organization.slug)
    assert_equal "Ada Lovelace", @user.reload.name
  end

  test "the profile form can't change the email" do
    email = @user.email
    put user_settings_url, params: { user: { name: "Ada", email: "someone-else@example.com" } }, as: :json, headers: inertia

    assert_equal email, @user.reload.email
  end

  test "a blank name is refused with its error" do
    put user_settings_url, params: { user: { name: "", email: @user.email } }, as: :json, headers: inertia

    assert_equal "Ada", @user.reload.name
    get user_settings_url, headers: inertia.merge("X-Inertia-Version" => ViteRuby.digest)
    assert_equal "Settings/User", response.parsed_body["component"]
    assert_equal [ "can't be blank" ], response.parsed_body.dig("props", "errors", "name")
  end

  test "Account has the profile, two-factor, Passkeys and Signed-in clients, and no token card: they are on Get started" do
    @organization.update!(dispatcher_url: "http://10.100.0.3:8080")
    stub_request(:any, %r{\Ahttp://10\.100\.0\.3:8080})

    get user_path(org_slug: @organization.slug), headers: inertia.merge("X-Inertia-Version" => ViteRuby.digest)

    assert_response :success
    assert_equal "Settings/User", response.parsed_body["component"]
    props = response.parsed_body["props"]
    assert_empty %w[user authenticator_app recovery_codes_left passkey_offer passkeys signed_in_clients] - props.keys
    assert_not props.key?("forge_token"), "the Personal Bitbucket token is on Get started"
    assert_not props.key?("dev_environment_sign_in"), "the dev environment sign-in switch is on Get started"
    assert_not_requested :any, %r{\Ahttp://10\.100\.0\.3:8080}
  end

  private

  def inertia
    { "X-Inertia" => "true" }
  end
end
