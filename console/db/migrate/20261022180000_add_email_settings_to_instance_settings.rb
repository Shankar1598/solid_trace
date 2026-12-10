# frozen_string_literal: true

class AddEmailSettingsToInstanceSettings < ActiveRecord::Migration[8.1]
  def change
    add_column :instance_settings, :smtp_address, :string
    add_column :instance_settings, :smtp_port, :integer, default: 587, null: false
    add_column :instance_settings, :smtp_username, :string
    add_column :instance_settings, :smtp_password, :text
    add_column :instance_settings, :mail_from, :string
  end
end
