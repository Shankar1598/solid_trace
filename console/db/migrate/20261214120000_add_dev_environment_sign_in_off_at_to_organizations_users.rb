# frozen_string_literal: true

class AddDevEnvironmentSignInOffAtToOrganizationsUsers < ActiveRecord::Migration[8.1]
  def change
    add_column :organizations_users, :dev_environment_sign_in_off_at, :datetime
  end
end
