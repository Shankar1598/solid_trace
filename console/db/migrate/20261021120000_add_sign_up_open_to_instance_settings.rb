# frozen_string_literal: true

class AddSignUpOpenToInstanceSettings < ActiveRecord::Migration[8.1]
  def change
    add_column :instance_settings, :sign_up_open, :boolean, default: false, null: false
  end
end
