# frozen_string_literal: true

class AddTraceRetentionDays < ActiveRecord::Migration[8.1]
  def change
    add_column :instance_settings, :default_trace_retention_days, :integer, default: 14, null: false
    add_column :projects, :trace_retention_days, :integer
  end
end
