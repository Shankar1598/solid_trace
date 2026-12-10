# frozen_string_literal: true

class AddParentToApiTokens < ActiveRecord::Migration[8.1]
  def change
    add_reference :api_tokens, :parent, foreign_key: { to_table: :api_tokens, on_delete: :cascade }
  end
end
