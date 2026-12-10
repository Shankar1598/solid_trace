# frozen_string_literal: true

module Oauth
  class CleanupJob < ApplicationJob
    queue_as :default

    KEEP_TOKENS = 7.days
    GRANT_WITHOUT_TOKEN = 10.minutes
    KEEP_CLIENTS = 7.days

    def perform
      now = Time.current
      Token.where(expires_at: ...now - KEEP_TOKENS).or(Token.where(revoked_at: ...now - KEEP_TOKENS)).delete_all
      Token.where(oauth_grant_id: Grant.where(revoked_at: ...now - KEEP_TOKENS).select(:id)).delete_all
      Grant.where(first_token_at: nil, created_at: ...now - GRANT_WITHOUT_TOKEN).destroy_all
      Code.where(expires_at: ...now).delete_all
      PendingRequest.expired.delete_all
      Client.where(created_at: ...now - KEEP_CLIENTS).where.missing(:grants, :codes, :pending_requests).delete_all
    end
  end
end
