# frozen_string_literal: true

module UsesPasskeys
  extend ActiveSupport::Concern

  CHALLENGE_LASTS = 5.minutes

  private

  def passkey_offer
    @passkey_offer ||= PasskeyOffer.current
  end

  def passkeys_here?
    passkey_offer.here?(request.base_url)
  end

  def passkey_offer_prop
    passkey_offer.as_json.merge(here: passkeys_here?)
  end

  def passkeys_elsewhere
    if passkey_offer.offered?
      "Passkeys work at #{passkey_offer.url}."
    else
      "Passkeys aren't offered on this install. #{passkey_offer.reason}"
    end
  end

  def remember_passkey_challenge(purpose, options)
    session[:passkey_challenges] = kept_passkey_challenges.merge(
      purpose.to_s => { "challenge" => options.challenge, "at" => Time.current.to_i },
    )
    options
  end

  def take_passkey_challenge(purpose)
    kept = kept_passkey_challenges[purpose.to_s]
    session[:passkey_challenges] = kept_passkey_challenges.except(purpose.to_s)
    return unless kept.is_a?(Hash) && Time.at(kept["at"].to_i) > CHALLENGE_LASTS.ago

    kept["challenge"]
  end

  def kept_passkey_challenges
    kept = session[:passkey_challenges]
    kept.is_a?(Hash) ? kept : {}
  end

  def passkey_credential(credential = params[:credential])
    credential.respond_to?(:to_unsafe_h) ? credential.to_unsafe_h : {}
  end

  def second_step_answer(purpose, given = params)
    answer = { code: given[:code], recovery_code: given[:recovery_code] }
    if given[:credential].present? && passkeys_here?
      answer[:passkey] = { credential: passkey_credential(given[:credential]), challenge: take_passkey_challenge(purpose), offer: passkey_offer }
    end
    answer
  end

  def second_step_refused(given = params)
    if given[:credential].present?
      "That Passkey didn't work. Try again, or use a Recovery code."
    else
      "That code didn't work. Try the newest one from your app."
    end
  end

  def redirect_removing_factor(what)
    if yield
      notice = current_user.two_factor? ? "#{what} removed." : "#{what} removed. Two-factor is off."
      redirect_back_or_to user_settings_page, notice: notice
    else
      redirect_back_or_to user_settings_page, alert: second_step_refused
    end
  rescue User::TwoFactor::Required => e
    redirect_back_or_to user_settings_page, alert: e.message
  end

  def factor_proof
    second_step_answer(:proof, proof_params).merge(password: proof_params[:password])
  end

  def factor_proof_refused
    current_user.two_factor? ? second_step_refused(proof_params) : "That password didn't work."
  end

  def proof_params
    proof = params[:proof]
    proof.is_a?(ActionController::Parameters) ? proof : ActionController::Parameters.new
  end

  def passkey_proof_options(user, purpose)
    options = passkey_offer.relying_party.options_for_authentication(
      allow: user.passkeys.where(host: passkey_offer.host).pluck(:credential_id), user_verification: "required",
    )
    remember_passkey_challenge(purpose, options)
  end

  def refuse_passkey_options_elsewhere
    render json: { error: passkeys_elsewhere }, status: :unprocessable_entity unless passkeys_here?
  end
end
