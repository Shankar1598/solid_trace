# frozen_string_literal: true

# The commits of each PR that no review saw, as PullRequestStatesJob found
# them the last time that it read the PR (PullRequestState.after_review).
# Null until that read.
class AddAfterReviewToPullRequestStates < ActiveRecord::Migration[8.1]
  def change
    add_column :pull_request_states, :after_review, :json
  end
end
