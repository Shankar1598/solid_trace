# frozen_string_literal: true

class AddLogFileOrderToProjects < ActiveRecord::Migration[8.1]
  def change
    add_column :projects, :log_file_order, :json
  end
end
