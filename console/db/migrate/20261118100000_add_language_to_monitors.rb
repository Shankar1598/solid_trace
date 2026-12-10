# frozen_string_literal: true

class AddLanguageToMonitors < ActiveRecord::Migration[8.1]
  def change
    add_column :monitors, :language, :string, default: "query", null: false
  end
end
