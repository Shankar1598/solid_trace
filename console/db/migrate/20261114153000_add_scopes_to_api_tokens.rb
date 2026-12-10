# frozen_string_literal: true

class AddScopesToApiTokens < ActiveRecord::Migration[8.1]
  def change
    add_column :api_tokens, :scopes, :json, null: false, default: []
    add_reference :api_tokens, :organization, foreign_key: { on_delete: :cascade }
    add_column :api_tokens, :expires_at, :datetime
    add_column :api_tokens, :agent_session_ids, :json
    add_reference :api_tokens, :project, foreign_key: { on_delete: :cascade }
  end
end
