# frozen_string_literal: true

# The entries of the Agent Project's captured repositories whose agents are
# told to keep their Agent tasks. An Admin turns each on; each one is an
# entry of captured_repositories. EventStore gives them with the captured
# repositories (ADR 0001), and the CLI tells the agent at SessionStart.
class AddTaskListRepositoriesToProjects < ActiveRecord::Migration[8.1]
  def change
    add_column :projects, :task_list_repositories, :json, null: false, default: []
  end
end
