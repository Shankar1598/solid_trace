# frozen_string_literal: true

class RemoveLogFileOrderFromProjects < ActiveRecord::Migration[8.1]
  def change
    remove_column :projects, :log_file_order, :json
  end
end
