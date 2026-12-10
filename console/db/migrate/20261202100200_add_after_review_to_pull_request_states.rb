# frozen_string_literal: true

class AddAfterReviewToPullRequestStates < ActiveRecord::Migration[8.1]
  def change
    add_column :pull_request_states, :after_review, :json
  end
end
