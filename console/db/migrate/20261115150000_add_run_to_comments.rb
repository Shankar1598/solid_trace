# frozen_string_literal: true

class AddRunToComments < ActiveRecord::Migration[8.1]
  def change
    add_column :comments, :run_id, :string
    change_column_null :comments, :organization_user_id, true
  end
end
