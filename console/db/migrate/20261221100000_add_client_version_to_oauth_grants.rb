# frozen_string_literal: true

class AddClientVersionToOauthGrants < ActiveRecord::Migration[8.1]
  def change
    add_column :oauth_grants, :client_version, :string
  end
end
