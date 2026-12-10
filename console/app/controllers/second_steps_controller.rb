# frozen_string_literal: true

class SecondStepsController < ApplicationController
  include UsesPasskeys

  EXPIRED = "That sign-in took too long. Sign in again."

  layout "auth"
  allow_unauthenticated_access
  limit_tries(only: :create) { second_step_path }
  before_action :set_pending_step
  before_action :refuse_passkey_options_elsewhere, only: :passkey_options

  def new
    render inertia: "Sessions/SecondStep", props: {
      authenticator_app: @user.authenticator_app?,
      passkey: passkeys_here? && @user.passkeys.exists?(host: passkey_offer.host),
    }
  end

  def passkey_options
    render json: passkey_proof_options(@user, :second_step)
  end

  def create
    if (accepted = @user.pass_second_step(second_step_answer(:second_step)))
      clear_second_step
      start_new_session_for @user, remember_me: @remember_me
      redirect_to after_authentication_url, notice: (recovery_codes_left_notice if accepted == :recovery_code)
    else
      redirect_to second_step_path, alert: second_step_refused
    end
  end

  private

  def recovery_codes_left_notice
    left = @user.recovery_codes_left
    return "Signed in with your last Recovery code. Make new ones on Settings → User." if left.zero?

    "Signed in with a Recovery code. #{left} left."
  end

  def set_pending_step
    @user, @remember_me = pending_second_step
    return if @user

    clear_second_step
    if action_name == "passkey_options"
      render json: { error: EXPIRED }, status: :unprocessable_entity
    else
      redirect_to login_path, alert: EXPIRED
    end
  end
end
