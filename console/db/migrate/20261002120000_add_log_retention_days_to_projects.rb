# frozen_string_literal: true

class AddLogRetentionDaysToProjects < ActiveRecord::Migration[8.1]
  def change
    add_column :projects, :log_retention_days, :integer
  end
end
