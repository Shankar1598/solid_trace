# frozen_string_literal: true

class CreateLogTransformVersions < ActiveRecord::Migration[8.1]
  def change
    create_table :log_transform_versions do |t|
      t.references :project, null: false, foreign_key: { on_delete: :cascade }, index: false
      t.text :program, null: false, default: ""
      t.references :user, foreign_key: { on_delete: :nullify }
      t.datetime :created_at, null: false
    end
    add_index :log_transform_versions, [ :project_id, :id ]
  end
end
