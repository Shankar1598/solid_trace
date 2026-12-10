# frozen_string_literal: true

class AddPublishedDescriptionsToOauth < ActiveRecord::Migration[8.1]
  def change
    add_column :oauth_clients, :fetched_at, :datetime
    add_column :oauth_clients, :fresh_until, :datetime
    add_column :oauth_clients, :fetch_started_at, :datetime

    add_column :oauth_pending_requests, :client_id, :string
    change_column_null :oauth_pending_requests, :oauth_client_id, true
  end
end
