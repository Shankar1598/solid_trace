# frozen_string_literal: true

class PasskeySignInsController < ApplicationController
  include UsesPasskeys

  allow_unauthenticated_access
  limit_tries(only: :create) { login_path }
  before_action :refuse_passkey_options_elsewhere, only: :options

  def options
    options = passkey_offer.relying_party.options_for_authentication(user_verification: "required")
    render json: remember_passkey_challenge(:sign_in, options)
  end

  def create
    clear_second_step
    passkey = passkeys_here? && Passkey.accept(passkey_credential, challenge: take_passkey_challenge(:sign_in), offer: passkey_offer)
    if passkey
      start_new_session_for passkey.user, remember_me: remember_me?
      redirect_to after_authentication_url
    else
      redirect_to login_path, alert: "That Passkey didn't sign you in. Try again, or use your password."
    end
  end
end
