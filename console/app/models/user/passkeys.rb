# frozen_string_literal: true

module User::Passkeys
  extend ActiveSupport::Concern

  included do
    has_many :passkeys, dependent: :delete_all
  end

  def passkey_creation_options(offer)
    update!(webauthn_id: WebAuthn.generate_user_id) if webauthn_id.blank?
    offer.relying_party.options_for_registration(
      user: { id: webauthn_id, name: email, display_name: name },
      exclude: passkeys.where(host: offer.host).pluck(:credential_id),
      authenticator_selection: { residentKey: "required", requireResidentKey: true, userVerification: "required" },
    )
  end

  def add_passkey(credential, challenge:, offer:, name:)
    return unless challenge && (relying_party = offer.relying_party)

    made = Passkey.read_answer(credential) { relying_party.verify_registration(credential, challenge, user_verification: true) }
    return unless made

    passkeys.create!(credential_id: made.id, public_key: made.public_key, sign_count: made.sign_count,
      host: offer.host, name: name.to_s.strip.presence || "Passkey")
  end
end
