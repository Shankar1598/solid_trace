# frozen_string_literal: true

class AddInvitedToUsers < ActiveRecord::Migration[8.1]
  def change
    add_column :users, :invited, :boolean, default: false, null: false
  end
end
