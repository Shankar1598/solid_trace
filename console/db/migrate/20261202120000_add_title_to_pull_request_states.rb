# frozen_string_literal: true

# The title of each PR, as PullRequestStatesJob read it from its forge.
# Null until that read: the job reads a merged or closed PR with no title
# one more time.
class AddTitleToPullRequestStates < ActiveRecord::Migration[8.1]
  def change
    add_column :pull_request_states, :title, :string
  end
end
