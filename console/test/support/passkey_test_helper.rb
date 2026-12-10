# frozen_string_literal: true

require "webauthn/fake_client"

module PasskeyTestHelper
  CONSOLE_URL = "https://console.example.com"

  private

  def open_console_at(url = CONSOLE_URL)
    InstanceSetting.current.update!(console_url: url)
    send_requests_to(url)
  end

  def send_requests_to(url)
    reset!
    uri = URI(url)
    host! uri.port == uri.default_port ? uri.host : "#{uri.host}:#{uri.port}"
    https!(uri.scheme == "https")
  end

  def passkey_client(origin = CONSOLE_URL)
    @passkey_clients ||= {}
    @passkey_clients[origin] ||= WebAuthn::FakeClient.new(origin)
  end

  def add_passkey(name: "MacBook", client: passkey_client, user_verified: true, proof: { password: "password" }, org: nil)
    options = creation_options
    credential = client.create(challenge: options["challenge"], rp_id: options.dig("rp", "id"), user_verified: user_verified)
    post passkeys_url, params: { name: name, credential: credential, proof: proof, org: org }.compact, as: :json
    @recovery_codes = flash[:recovery_codes]["codes"] if response.redirect? && response.location == recovery_codes_url
    options
  end

  def passkey_proof(client = passkey_client)
    post proof_options_passkeys_url, as: :json
    assert_response :success
    client.get(challenge: response.parsed_body["challenge"], user_verified: true)
  end

  def creation_options
    post creation_options_passkeys_url, as: :json
    assert_response :success
    response.parsed_body
  end

  def sign_in_with_passkey(client: passkey_client, remember_me: false, **get_options)
    post passkey_sign_in_options_url, as: :json
    assert_response :success
    options = response.parsed_body
    credential = client.get(challenge: options["challenge"], rp_id: options["rpId"], user_verified: true, **get_options)
    post passkey_sign_in_url, params: { credential: credential, remember_me: remember_me }, as: :json
  end

  def user_settings_page
    get user_settings_url, headers: inertia_headers
    assert_equal "Settings/User", response.parsed_body["component"]
    response.parsed_body["props"]
  end

  def inertia_headers
    { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }
  end
end
