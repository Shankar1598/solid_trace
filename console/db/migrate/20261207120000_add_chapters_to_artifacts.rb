# frozen_string_literal: true

# The chapter markers of an MP4 Artifact, which EventStore reads at upload:
# [{ start_ms, title }], null for a file with none.
class AddChaptersToArtifacts < ActiveRecord::Migration[8.1]
  def change
    add_column :artifacts, :chapters, :json
  end
end
