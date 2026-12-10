# frozen_string_literal: true

module Oauth
  class Code < ApplicationRecord
    LASTS = 60.seconds

    belongs_to :client, class_name: "Oauth::Client", foreign_key: :oauth_client_id, inverse_of: :codes, optional: true
    belongs_to :grant, class_name: "Oauth::Grant", foreign_key: :oauth_grant_id, optional: true, inverse_of: :codes

    validates :kind, inclusion: { in: %w[authorization device] }
    validates :client, presence: true, unless: :client_id?

    def self.issue_authorization!(grant:, code_challenge:, redirect_uri:, resource:)
      secret = Secret.generate
      code = create!(kind: "authorization", code_digest: Secret.digest(secret), client: grant.client, grant: grant,
                     code_challenge: code_challenge, redirect_uri: redirect_uri, scopes: grant.scopes,
                     resource: resource, expires_at: LASTS.from_now)
      [ code, secret ]
    end

    def self.find_by_secret(secret)
      return unless secret.is_a?(String) && secret.present?

      find_by(code_digest: Secret.digest(secret))
    end

    def expired?
      expires_at <= Time.current
    end

    def use!
      self.class.where(id: id, used_at: nil).update_all(used_at: Time.current) == 1
    end

    def waiting?
      !expired? && oauth_grant_id.nil? && denied_at.nil? && used_at.nil?
    end

    def approve!(grant)
      waiting_row.update_all(oauth_grant_id: grant.id) == 1
    end

    def deny!
      waiting_row.update_all(denied_at: Time.current) == 1
    end

    # Records a poll of the device code. True when the program waited its
    # poll interval since the last poll; else the interval gets
    # DeviceCode::SLOW_DOWN more seconds (RFC 8628 §3.5), and false.
    def poll!
      now = Time.current
      waited = self.class.where(id: id).where("last_poll_at IS NULL OR last_poll_at <= ?", now - poll_interval.seconds)
        .update_all(last_poll_at: now)
      return true if waited == 1

      self.class.where(id: id).update_all([ "poll_interval = poll_interval + ?, last_poll_at = ?", DeviceCode::SLOW_DOWN, now ])
      false
    end

    private

    def waiting_row
      self.class.where(id: id, oauth_grant_id: nil, denied_at: nil, used_at: nil).where("expires_at > ?", Time.current)
    end
  end
end
