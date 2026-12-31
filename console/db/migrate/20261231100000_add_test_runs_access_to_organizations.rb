# frozen_string_literal: true

class AddTestRunsAccessToOrganizations < ActiveRecord::Migration[8.1]
  def change
    add_column :organizations, :test_runs_access, :json, null: false, default: []
  end
end
