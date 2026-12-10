# frozen_string_literal: true

class AddInstanceAdminToUsers < ActiveRecord::Migration[8.1]
  def change
    add_column :users, :instance_admin, :boolean, default: false, null: false
  end
end
