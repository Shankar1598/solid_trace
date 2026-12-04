# frozen_string_literal: true

class AddExpiresAtToSessions < ActiveRecord::Migration[8.1]
  def change
    add_column :sessions, :expires_at, :datetime
    change_column_null :sessions, :expires_at, false, 7.days.from_now
  end
end
