# frozen_string_literal: true

class AddLogMcpReadsToInstanceSettings < ActiveRecord::Migration[8.1]
  def change
    add_column :instance_settings, :log_mcp_reads, :boolean, default: true, null: false
  end
end
