# frozen_string_literal: true

class RenameNotificationEventTypeToKind < ActiveRecord::Migration[8.1]
  def change
    rename_column :notifications, :event_type, :kind
    add_column :notifications, :attempts, :integer, default: 0, null: false
  end
end
