# frozen_string_literal: true

class AddEvidenceRetentionDaysToProjects < ActiveRecord::Migration[8.1]
  def change
    add_column :projects, :evidence_retention_days, :integer, default: 90, null: false
  end
end
