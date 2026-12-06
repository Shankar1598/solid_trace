# frozen_string_literal: true

# Evidence files are Artifacts now. EventStore writes the artifacts table and
# reads projects.artifact_retention_days (event_store/storage/artifacts.go and
# console_settings.go, ADR 0001: change both in the same commit). Its insert
# names the partial unique index's columns in ON CONFLICT, so the index keeps
# its WHERE deleted_at IS NULL.
class RenameEvidenceFilesToArtifacts < ActiveRecord::Migration[8.1]
  def change
    rename_table :evidence_files, :artifacts
    rename_index :artifacts, "index_evidence_files_on_session_and_sha256", "index_artifacts_on_session_and_sha256"
    rename_column :projects, :evidence_retention_days, :artifact_retention_days
  end
end
