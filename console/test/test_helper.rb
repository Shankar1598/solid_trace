# frozen_string_literal: true

ENV["RAILS_ENV"] ||= "test"
require_relative "../config/environment"
require "rails/test_help"

# Without node_modules, Vite's test auto-build runs `bun x vite`, which finds the
# vite_ruby binstub on PATH and calls itself until memory runs out.
unless Rails.root.join("node_modules/.bin/vite").exist?
  abort "node_modules is missing: run `bun install` in console/ before running tests."
end

module ActiveSupport
  class TestCase
    include FactoryBot::Syntax::Methods
  end
end

Dir[File.expand_path("support/**/*.rb", __dir__)].each { |file| require file }

module IntegrationTestHelper
  def sign_in_as(user, password: "password", passkey: nil)
    post login_url, params: { email: user.email, password: password }
    return unless response.redirect? && response.location == second_step_url

    user.reload
    if user.authenticator_app? && !passkey
      step = [ Time.current.to_i / User::TwoFactor::STEP, user.authenticator_last_step.to_i + 1 ].max
      post second_step_url, params: { code: ROTP::TOTP.new(user.authenticator_secret).at(step * User::TwoFactor::STEP) }
    else
      finish_second_step_with_passkey(passkey || passkey_client)
    end
  end

  def finish_second_step_with_passkey(client)
    post second_step_passkey_options_url, as: :json
    challenge = response.parsed_body["challenge"]
    post second_step_url, params: { credential: client.get(challenge: challenge, user_verified: true) }, as: :json
  end
end
