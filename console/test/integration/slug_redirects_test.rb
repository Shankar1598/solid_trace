# frozen_string_literal: true

require "test_helper"

# The routes that redirect with the Organization slug of the path, which
# a router decodes: a slug with an encoded "/" must not send the browser to
# another host.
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

  test "the settings link goes to the Organization settings" do
    get "/acme/settings"

    assert_response :moved_permanently
    assert_equal "http://www.example.com/acme/settings/organization", response.location
  end

  test "the settings link with an encoded host as its slug does not leave the host" do
    get "/%2Fevil%2Ecom/settings"

    assert_not_equal "evil.com", URI(response.location.to_s).host if response.redirect?
    assert_response :not_found
  end
end
