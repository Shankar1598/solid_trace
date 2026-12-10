# frozen_string_literal: true

class AddFactorySenderToIntegrations < ActiveRecord::Migration[8.1]
  def change
    add_column :integrations, :sender_id, :string
    add_column :integrations, :sender_secret, :text
    add_column :instance_settings, :dispatcher_webhook_url, :string
  end
end
