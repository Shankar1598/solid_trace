# frozen_string_literal: true

module Oauth
  class PendingRequest < ApplicationRecord
    LASTS = 10.minutes
    KEEP = 3
    SESSION_KEY = :oauth_requests

    belongs_to :client, class_name: "Oauth::Client", foreign_key: :oauth_client_id, inverse_of: :pending_requests,
                        optional: true
    belongs_to :code, class_name: "Oauth::Code", foreign_key: :oauth_code_id, optional: true

    validates :client, presence: true, unless: :client_id?

    before_validation -> { self.key ||= Secret.generate }, on: :create

    scope :fresh, -> { where(created_at: LASTS.ago..) }
    scope :expired, -> { where(created_at: ...LASTS.ago) }

    def self.keep!(**attributes)
      expired.delete_all
      create!(**attributes)
    end

    def self.find_in_session(session, key, device: false)
      return unless key.is_a?(String) && Array(session[SESSION_KEY]).include?(key)

      requests = device ? fresh.where.not(oauth_code_id: nil) : fresh.where(oauth_code_id: nil)
      requests.find_by(key: key)
    end

    def published?
      client_id.present?
    end

    def remember(session)
      keys = Array(session[SESSION_KEY]) + [ key ]
      dropped = keys.shift([ keys.size - KEEP, 0 ].max)
      self.class.where(key: dropped).delete_all if dropped.any?
      session[SESSION_KEY] = keys
    end

    def finish(session)
      session[SESSION_KEY] = Array(session[SESSION_KEY]) - [ key ]
      destroy
    end
  end
end
