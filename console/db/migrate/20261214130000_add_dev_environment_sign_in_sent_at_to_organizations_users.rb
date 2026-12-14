# frozen_string_literal: true

class AddDevEnvironmentSignInSentAtToOrganizationsUsers < ActiveRecord::Migration[8.1]
  def up
    add_column :organizations_users, :dev_environment_sign_in_sent_at, :datetime
    # Before this column, the switch revoked a sign-in token that the Dispatcher did not take. So each sign-in
    # token that is in the table went to the Dispatcher when it was made.
    execute <<~SQL.squish
      UPDATE organizations_users SET dev_environment_sign_in_sent_at = (
        SELECT MAX(api_tokens.created_at) FROM api_tokens
        WHERE api_tokens.user_id = organizations_users.user_id
          AND api_tokens.organization_id = organizations_users.organization_id
          AND api_tokens.parent_id IS NULL
          AND api_tokens.scopes = '["sessions:write","mcp","tokens:create"]')
    SQL
  end

  def down
    remove_column :organizations_users, :dev_environment_sign_in_sent_at
  end
end
