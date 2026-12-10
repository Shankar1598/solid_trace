# frozen_string_literal: true

class PasskeysController < ApplicationController
  include UsesPasskeys
  include ShowsRecoveryCodes
  include ReturnsToOrganization

  limit_tries only: [ :create, :destroy ]
  before_action :refuse_passkey_options_elsewhere, only: [ :creation_options, :proof_options ]
  before_action :set_passkey, only: [ :update, :destroy ]

  def creation_options
    render json: remember_passkey_challenge(:add, current_user.passkey_creation_options(passkey_offer))
  end

  def create
    passkey = passkeys_here? && current_user.add_factor(factor_proof, keep_session: Current.session) {
      current_user.add_passkey(passkey_credential, challenge: take_passkey_challenge(:add), offer: passkey_offer, name: params[:name])
    }
    if passkey && current_user.new_recovery_codes
      redirect_showing_recovery_codes current_user.new_recovery_codes, continue_to: return_url, notice: "Passkey added."
    elsif passkey
      redirect_back_or_to user_settings_page, notice: "Passkey added."
    else
      redirect_back_or_to user_settings_page, alert: passkeys_here? ? "That Passkey couldn't be added. Try again." : passkeys_elsewhere
    end
  rescue User::TwoFactor::WrongProof
    redirect_back_or_to user_settings_page, alert: factor_proof_refused
  end

  def update
    if @passkey.update(name: params[:name].to_s)
      redirect_back_or_to user_settings_page, notice: "Passkey renamed."
    else
      redirect_back_or_to user_settings_page, alert: "Name #{@passkey.errors[:name].to_sentence}."
    end
  end

  def proof_options
    render json: passkey_proof_options(current_user, :proof)
  end

  def destroy
    redirect_removing_factor("Passkey") { current_user.remove_passkey(@passkey, second_step_answer(:proof)) }
  end

  private

  def set_passkey
    @passkey = current_user.passkeys.find(params[:id])
  end
end
