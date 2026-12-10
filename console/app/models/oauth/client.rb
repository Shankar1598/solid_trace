# frozen_string_literal: true

module Oauth
  class Client < ApplicationRecord
    KINDS = %w[dcr cimd first_party].freeze
    AUTH_METHODS = %w[none client_secret_basic client_secret_post].freeze
    UNNAMED = "Unnamed client"
    MAX_URI = 512
    DEFAULT_GRANT_TYPES = %w[authorization_code refresh_token].freeze
    FIRST_PARTY_ID = "solidtrace-cli"
    FIRST_PARTY = {
      kind: "first_party", name: "SolidTrace CLI", redirect_uris: [ "http://127.0.0.1/callback" ],
      grant_types: [ *DEFAULT_GRANT_TYPES, DeviceCode::GRANT_TYPE ], token_endpoint_auth_method: "none",
    }.freeze
    FIRST_PARTY_NOTE = "Checked: the SolidTrace CLI, part of Console"

    has_many :grants, class_name: "Oauth::Grant", foreign_key: :oauth_client_id, dependent: :destroy, inverse_of: :client
    has_many :codes, class_name: "Oauth::Code", foreign_key: :oauth_client_id, dependent: :delete_all, inverse_of: :client
    has_many :pending_requests, class_name: "Oauth::PendingRequest", foreign_key: :oauth_client_id, dependent: :delete_all,
                                inverse_of: :client

    validates :kind, inclusion: { in: KINDS }
    validates :client_id, presence: true, uniqueness: true
    validates :name, presence: true, length: { maximum: 100 }
    validate :first_party_id_only_for_first_party

    def self.named(client_id)
      return unless client_id.is_a?(String) && client_id.present?
      return first_party if client_id == FIRST_PARTY_ID

      find_by(client_id: client_id)
    end

    def self.first_party
      client = find_by(client_id: FIRST_PARTY_ID) ||
               create_or_find_by!(client_id: FIRST_PARTY_ID) { |row| row.assign_attributes(FIRST_PARTY) }
      raise "The oauth_clients row #{FIRST_PARTY_ID} is not the built-in client" unless client.first_party?

      kept = FIRST_PARTY.keys.to_h { |key| [ key, client.public_send(key) ] }
      client.update!(FIRST_PARTY) unless kept == FIRST_PARTY
      client
    end

    def self.allowed_redirect_uri?(uri)
      return false unless uri.is_a?(String) && uri.length <= MAX_URI

      parsed = URI(uri)
      return false if parsed.host.blank? || parsed.fragment || parsed.userinfo

      case parsed.scheme&.downcase
      when "https" then true
      when "http" then loopback?(parsed.host)
      else false
      end
    rescue URI::InvalidURIError
      false
    end

    def self.loopback?(host)
      Issuer::LOOPBACK_HOSTS.include?(host.to_s.downcase)
    end

    # Whether uri matches one of the registered redirect URIs: exactly, or
    # for loopback, on scheme, path and query with any port, the three
    # loopback hosts being one host (RFC 8252 §7.3).
    def redirect_uri_registered?(uri)
      return false unless uri.is_a?(String) && uri.length <= MAX_URI

      redirect_uris.any? { |registered| registered == uri || same_loopback_uri?(registered, uri) }
    end

    def loopback_only?
      redirect_uris.present? && redirect_uris.all? { |uri| self.class.loopback?(URI(uri).host) }
    rescue URI::InvalidURIError
      false
    end

    def name_checked?
      kind == "cimd" || first_party?
    end

    def first_party?
      kind == "first_party"
    end

    def name_note
      if first_party?
        FIRST_PARTY_NOTE
      elsif name_checked?
        "Checked: published at #{published_host}"
      end
    end

    def device_grant?
      grant_types.include?(DeviceCode::GRANT_TYPE)
    end

    def published_host
      URI(client_id).host if kind == "cimd"
    end

    def host
      return if first_party?

      published_host || redirect_uris.filter_map { |uri| uri_host(uri) }.uniq.join(", ")
    end

    def fresh?
      fetched? && fresh_until&.future?
    end

    def fetched?
      fetched_at.present?
    end

    def start_fetch!
      now = Time.current
      started = self.class.where(id: id)
        .where("fetch_started_at IS NULL OR fetch_started_at < ?", now - PublishedDescription::FETCH_LASTS)
        .update_all(fetch_started_at: now)
      started == 1
    end

    def end_fetch!
      self.class.where(id: id).update_all(fetch_started_at: nil)
    end

    def keep_description!(document, fresh_for:)
      name = document["client_name"]
      name = name.is_a?(String) && name.strip.present? ? name.strip.first(100) : UNNAMED
      grant_types = Array(document["grant_types"]).select { |type| type.is_a?(String) }.presence || DEFAULT_GRANT_TYPES
      now = Time.current
      update!(name: name, redirect_uris: Array(document["redirect_uris"]).select { |uri| self.class.allowed_redirect_uri?(uri) },
              grant_types: grant_types, token_endpoint_auth_method: "none", metadata: document,
              fetched_at: now, fresh_until: now + fresh_for)
    end

    def public_client?
      token_endpoint_auth_method == "none"
    end

    def authenticates?(secret)
      return secret.nil? if public_client?

      secret.is_a?(String) && secret.present? && client_secret_digest.present? &&
        ActiveSupport::SecurityUtils.secure_compare(Secret.digest(secret), client_secret_digest)
    end

    private

    def first_party_id_only_for_first_party
      return if (client_id == FIRST_PARTY_ID) == first_party?

      errors.add(:client_id, "is #{FIRST_PARTY_ID} for the built-in client, and only for it")
    end

    def uri_host(uri)
      URI(uri).host
    rescue URI::InvalidURIError
      nil
    end

    def same_loopback_uri?(registered, uri)
      a = URI(registered)
      b = URI(uri)
      a.scheme == "http" && b.scheme == "http" && self.class.loopback?(a.host) && self.class.loopback?(b.host) &&
        a.path == b.path && a.query == b.query && b.fragment.nil? && b.userinfo.nil?
    rescue URI::InvalidURIError
      false
    end
  end
end
