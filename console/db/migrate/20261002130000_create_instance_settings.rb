# frozen_string_literal: true

class CreateInstanceSettings < ActiveRecord::Migration[8.1]
  def change
    create_table :instance_settings do |t|
      t.boolean :sql_queries_enabled, null: false, default: false
      t.integer :default_log_retention_days, null: false, default: 30
      t.timestamps
    end
  end
end
