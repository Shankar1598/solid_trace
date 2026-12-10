# frozen_string_literal: true

class AddTaskListRepositoriesToProjects < ActiveRecord::Migration[8.1]
  def change
    add_column :projects, :task_list_repositories, :json, null: false, default: []
  end
end
