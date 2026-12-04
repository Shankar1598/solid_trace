# frozen_string_literal: true

class AddTitleToPullRequestStates < ActiveRecord::Migration[8.1]
  def change
    add_column :pull_request_states, :title, :string
  end
end
