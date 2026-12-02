# frozen_string_literal: true

# The state of each PR of an Agent Project's Review records, as its forge
# (Bitbucket Cloud or GitHub) gave it the last time that
# PullRequestStatesJob read it. url is the PR's URL as the Review record has
# it, in lower case and with no "/" at the end (PullRequestState.url_key).
class CreatePullRequestStates < ActiveRecord::Migration[8.1]
  def change
    create_table :pull_request_states do |t|
      t.references :project, null: false, foreign_key: { on_delete: :cascade }, index: false
      t.string :url, null: false
      t.string :state
      t.string :base
      t.string :merge_commit
      t.datetime :closed_at
      t.datetime :checked_at
      t.text :error
      t.timestamps
    end

    add_index :pull_request_states, %i[project_id url], unique: true
  end
end
