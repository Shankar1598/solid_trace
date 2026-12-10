# frozen_string_literal: true

module Oauth
  class ClearKeptPairJob < ApplicationJob
    queue_as :default

    def perform(token_id)
      Token.where(id: token_id).update_all(kept_access_token: nil, kept_refresh_token: nil)
    end
  end
end
