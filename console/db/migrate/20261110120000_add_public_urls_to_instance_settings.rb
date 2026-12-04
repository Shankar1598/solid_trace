# frozen_string_literal: true

class AddPublicUrlsToInstanceSettings < ActiveRecord::Migration[8.1]
  def change
    add_column :instance_settings, :console_url, :string
    add_column :instance_settings, :ingest_url, :string
  end
end
