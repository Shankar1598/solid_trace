# frozen_string_literal: true

class AddRunStartedAtToMonitors < ActiveRecord::Migration[8.1]
  def change
    add_column :monitors, :run_started_at, :datetime
  end
end
