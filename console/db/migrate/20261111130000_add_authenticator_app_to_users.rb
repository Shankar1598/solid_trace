# frozen_string_literal: true

class AddAuthenticatorAppToUsers < ActiveRecord::Migration[8.1]
  def change
    add_column :users, :authenticator_secret, :string
    add_column :users, :authenticator_confirmed_at, :datetime
    add_column :users, :authenticator_last_step, :integer
  end
end
