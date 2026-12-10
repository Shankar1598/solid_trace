# frozen_string_literal: true

class CreateSkillFeedbacks < ActiveRecord::Migration[8.1]
  def change
    create_table :skill_feedbacks do |t|
      t.references :organization, null: false, foreign_key: true, index: false
      t.references :organization_user, null: false, foreign_key: { to_table: :organizations_users }
      t.string :skill, null: false
      t.string :kind, null: false
      t.text :text, null: false
      t.string :pr
      t.string :agent_session_id
      t.string :trigger, null: false
      t.timestamps
    end
    add_index :skill_feedbacks, [ :organization_id, :created_at ]
  end
end
