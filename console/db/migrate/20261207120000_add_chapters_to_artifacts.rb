# frozen_string_literal: true

class AddChaptersToArtifacts < ActiveRecord::Migration[8.1]
  def change
    add_column :artifacts, :chapters, :json
  end
end
