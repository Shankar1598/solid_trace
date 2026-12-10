# frozen_string_literal: true

class AddConsoleSentryTogglesToInstanceSettings < ActiveRecord::Migration[8.1]
  def change
    add_column :instance_settings, :send_console_issues, :boolean, default: true, null: false
    add_column :instance_settings, :trace_console, :boolean, default: true, null: false
  end
end
