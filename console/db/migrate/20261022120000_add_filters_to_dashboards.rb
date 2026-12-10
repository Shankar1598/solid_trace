# frozen_string_literal: true

class AddFiltersToDashboards < ActiveRecord::Migration[8.1]
  def change
    add_column :dashboards, :filters, :json, null: false, default: []
  end
end
