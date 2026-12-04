# frozen_string_literal: true

class AddLanguageToDashboardCharts < ActiveRecord::Migration[8.1]
  def up
    add_column :dashboard_charts, :language, :string, default: "query"
    execute "UPDATE dashboard_charts SET language = NULL WHERE viz = 'text'"
  end

  def down
    remove_column :dashboard_charts, :language
  end
end
