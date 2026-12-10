# frozen_string_literal: true

class AddMinimumToMonitors < ActiveRecord::Migration[8.1]
  def change
    add_column :monitors, :minimum, :float
  end
end
