# frozen_string_literal: true

class AddChangeComparisonToMonitors < ActiveRecord::Migration[8.1]
  def change
    add_column :monitors, :compare, :string, default: "value", null: false
    add_column :monitors, :baseline, :string
    add_column :monitor_states, :last_baseline, :float
  end
end
