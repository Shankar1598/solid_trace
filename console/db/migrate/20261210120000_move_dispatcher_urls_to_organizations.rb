# frozen_string_literal: true

class MoveDispatcherUrlsToOrganizations < ActiveRecord::Migration[8.1]
  def up
    add_column :organizations, :dispatcher_url, :string
    add_column :organizations, :dispatcher_webhook_url, :string
    execute <<~SQL
      UPDATE organizations SET
        dispatcher_url = (SELECT dispatcher_url FROM instance_settings WHERE id = 1),
        dispatcher_webhook_url = (SELECT dispatcher_webhook_url FROM instance_settings WHERE id = 1)
    SQL
    remove_column :instance_settings, :dispatcher_url
    remove_column :instance_settings, :dispatcher_webhook_url
  end

  def down
    add_column :instance_settings, :dispatcher_url, :string
    add_column :instance_settings, :dispatcher_webhook_url, :string
    execute <<~SQL
      UPDATE instance_settings SET
        dispatcher_url = (SELECT dispatcher_url FROM organizations WHERE dispatcher_url IS NOT NULL ORDER BY id LIMIT 1),
        dispatcher_webhook_url = (SELECT dispatcher_webhook_url FROM organizations WHERE dispatcher_url IS NOT NULL ORDER BY id LIMIT 1)
    SQL
    remove_column :organizations, :dispatcher_url
    remove_column :organizations, :dispatcher_webhook_url
  end
end
