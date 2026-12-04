# frozen_string_literal: true

class TurnSqlQueriesOnByDefault < ActiveRecord::Migration[8.1]
  def change
    change_column_default :instance_settings, :sql_queries_enabled, from: false, to: true
  end
end
