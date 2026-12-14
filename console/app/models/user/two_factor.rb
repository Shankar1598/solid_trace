# frozen_string_literal: true

module User::TwoFactor
  extend ActiveSupport::Concern

  ISSUER = "SolidTrace"
  STEP = 30

  class Required < StandardError; end

  class WrongProof < StandardError; end

  included do
    encrypts :authenticator_secret
    has_many :recovery_codes, dependent: :delete_all

    # The users for whom two_factor? is true, in one query.
    scope :with_two_factor, -> { where.not(authenticator_confirmed_at: nil).or(where(id: Passkey.select(:user_id))) }
  end

  attr_reader :new_recovery_codes

  def two_factor?
    authenticator_app? || passkeys.exists?
  end

  def pass_second_step(answer)
    return unless two_factor?

    if answer[:recovery_code].present?
      :recovery_code if accept_recovery_code(answer[:recovery_code])
    elsif (passkey = answer[:passkey])
      :passkey if passkeys.accept(passkey[:credential], challenge: passkey[:challenge], offer: passkey[:offer])
    elsif authenticator_app? && accept_authenticator_code(answer[:code])
      :authenticator_app
    end
  end

  def add_factor(answer, keep_session:)
    had = two_factor?
    @new_recovery_codes = nil
    added = transaction do
      raise WrongProof unless had ? pass_second_step(answer) : authenticate_password(answer[:password].to_s)

      yield || raise(ActiveRecord::Rollback)
    end
    unless added
      reload # forgets the rolled-back proof
      return added
    end

    if !had && two_factor?
      sessions.where.not(id: keep_session).destroy_all
      @new_recovery_codes = make_recovery_codes
    end
    added
  end

  def make_recovery_codes
    codes = Array.new(RecoveryCode::SET_SIZE) { RecoveryCode.generate }
    transaction do
      recovery_codes.delete_all
      recovery_codes.insert_all!(codes.map { |code| { digest: RecoveryCode.digest(code) } })
    end
    codes
  end

  def recovery_codes_left
    recovery_codes.unused.count
  end

  def authenticator_app?
    authenticator_confirmed_at.present?
  end

  def set_up_authenticator_app
    return if authenticator_app?
    return if authenticator_secret_readable?

    update!(authenticator_secret: ROTP::Base32.random, authenticator_last_step: nil)
  end

  def authenticator_uri
    authenticator_totp.provisioning_uri(email)
  end

  def confirm_authenticator_app(code)
    return false if authenticator_app? || !authenticator_secret_readable?
    return false unless accept_authenticator_code(code)

    update!(authenticator_confirmed_at: Time.current)
  end

  def remove_authenticator_app(answer)
    remove_factor(answer) { forget_authenticator_app }
  end

  def remove_passkey(passkey, answer)
    remove_factor(answer) { passkey.destroy! }
  end

  def reset_two_factor
    transaction do
      forget_authenticator_app
      passkeys.delete_all
      recovery_codes.delete_all
      sessions.destroy_all
      oauth_grants.revoke_all!
    end
  end

  def organizations_requiring_two_factor
    organizations.where(require_two_factor: true).order(:name)
  end

  private

  def remove_factor(answer)
    transaction do
      next false unless pass_second_step(answer)

      yield
      unless two_factor?
        requiring = organizations_requiring_two_factor.pluck(:name)
        raise Required, "#{requiring.to_sentence} #{requiring.one? ? 'requires' : 'require'} Two-factor, " \
                        "so you can't remove your last factor." if requiring.any?

        recovery_codes.delete_all
      end
      true
    end
  rescue Required
    reload
    raise
  end

  def forget_authenticator_app
    update!(authenticator_secret: nil, authenticator_confirmed_at: nil, authenticator_last_step: nil)
  end

  def accept_recovery_code(code)
    recovery_codes.unused.where(digest: RecoveryCode.digest(code)).update_all(used_at: Time.current) == 1
  end

  def authenticator_totp
    ROTP::TOTP.new(authenticator_secret, issuer: ISSUER, interval: STEP)
  end

  def authenticator_secret_readable?
    authenticator_secret.present?
  rescue ActiveRecord::Encryption::Errors::Decryption
    false
  end

  def accept_authenticator_code(code)
    code = code.to_s.gsub(/\s/, "")
    return false unless code.match?(/\A\d{6}\z/) && authenticator_secret_readable?

    after = authenticator_last_step && authenticator_last_step * STEP
    at = authenticator_totp.verify(code, drift_behind: STEP, drift_ahead: STEP, after: after)
    return false unless at

    step = at / STEP
    accepted = User.where(id: id)
      .where("authenticator_last_step IS NULL OR authenticator_last_step < ?", step)
      .update_all(authenticator_last_step: step) == 1
    self.authenticator_last_step = step if accepted
    accepted
  end
end
