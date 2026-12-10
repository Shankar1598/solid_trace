# frozen_string_literal: true

class AddLogsTextMatchBudgetMbToInstanceSettings < ActiveRecord::Migration[8.1]
  def change
    add_column :instance_settings, :logs_text_match_budget_mb, :integer, default: 4096, null: false
  end
end
