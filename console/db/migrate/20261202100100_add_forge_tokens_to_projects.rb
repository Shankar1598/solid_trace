# frozen_string_literal: true

# The tokens with which PullRequestStatesJob reads the PRs of the Agent
# Project's Review records: Bitbucket Cloud's (with an email, Basic auth)
# and GitHub's. Project encrypts both tokens.
class AddForgeTokensToProjects < ActiveRecord::Migration[8.1]
  def change
    add_column :projects, :bitbucket_token, :text
    add_column :projects, :bitbucket_email, :string
    add_column :projects, :github_token, :text
  end
end
