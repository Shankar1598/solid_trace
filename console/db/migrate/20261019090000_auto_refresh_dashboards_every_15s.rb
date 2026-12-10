# frozen_string_literal: true

class AutoRefreshDashboardsEvery15s < ActiveRecord::Migration[8.1]
  def change
    change_column_default :dashboards, :auto_refresh, from: "off", to: "15s"
  end
end
