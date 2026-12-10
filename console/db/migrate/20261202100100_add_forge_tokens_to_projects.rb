# frozen_string_literal: true

class AddForgeTokensToProjects < ActiveRecord::Migration[8.1]
  def change
    add_column :projects, :bitbucket_token, :text
    add_column :projects, :bitbucket_email, :string
    add_column :projects, :github_token, :text
  end
end
