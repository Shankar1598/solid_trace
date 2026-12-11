# frozen_string_literal: true

class AddDeletedByAndChangedAtToArtifacts < ActiveRecord::Migration[8.1]
  def change
    add_reference :artifacts, :deleted_by_user, foreign_key: { to_table: :users, on_delete: :nullify }
    add_column :artifacts, :changed_at, :datetime
  end
end
