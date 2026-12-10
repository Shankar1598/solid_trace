# frozen_string_literal: true

module Oauth
  class ConsoleToken
    PREFIX = "stc_"
    LASTS = 5.minutes
    SCOPES = [ "factory" ].freeze
    PURPOSE = "console factory token"

    attr_reader :user, :organization, :issued_at, :expires_at

    def self.issue(user:, organization:, now: Time.current)
      unless user.organization_users.exists?(organization_id: organization.id)
        raise ArgumentError, "#{user.email} is not a member of #{organization.slug}"
      end

      expires_at = now + LASTS
      payload = { "user" => user.id, "organization" => organization.id, "iat" => now.to_i, "exp" => expires_at.to_i }
      PREFIX + verifier.generate(payload, expires_at: expires_at, purpose: PURPOSE)
    end

    def self.find_live(secret)
      return unless secret.is_a?(String) && secret.start_with?(PREFIX)

      payload = verifier.verified(secret.delete_prefix(PREFIX), purpose: PURPOSE)
      return unless payload.is_a?(Hash)

      membership = OrganizationUser.kept.includes(:user, :organization)
        .find_by(user_id: payload["user"], organization_id: payload["organization"])
      return unless membership

      new(user: membership.user, organization: membership.organization,
          issued_at: Time.zone.at(payload["iat"]), expires_at: Time.zone.at(payload["exp"]))
    end

    def self.verifier
      @verifier ||= ActiveSupport::MessageVerifier.new(
        Rails.application.key_generator.generate_key(PURPOSE, 64), digest: "SHA256", serializer: JSON, url_safe: true,
      )
    end
    private_class_method :verifier

    def initialize(user:, organization:, issued_at:, expires_at:)
      @user = user
      @organization = organization
      @issued_at = issued_at
      @expires_at = expires_at
    end

    def organization_id
      organization.id
    end

    def touch_last_used; end
  end
end
