# frozen_string_literal: true

class AddNotesAndStateToSkillFeedbacks < ActiveRecord::Migration[8.1]
  def change
    add_column :skill_feedbacks, :closed_at, :datetime

    create_table :skill_feedback_notes do |t|
      t.references :skill_feedback, null: false, foreign_key: { on_delete: :cascade }, index: false
      t.references :organization_user, null: false, foreign_key: { to_table: :organizations_users }
      t.text :text, null: false
      t.timestamps
    end
    add_index :skill_feedback_notes, [ :skill_feedback_id, :created_at ]
  end
end
