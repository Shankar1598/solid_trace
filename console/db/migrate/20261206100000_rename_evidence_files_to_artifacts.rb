# frozen_string_literal: true

# Evidence files are Artifacts now. EventStore writes the artifacts table and
# reads projects.artifact_retention_days (event_store/storage/artifacts.go and
# console_settings.go, ADR 0001: change both in the same commit). Its insert
# names the partial unique index's columns in ON CONFLICT, so the index keeps
# its WHERE deleted_at IS NULL.
#
# On SQLite, rename_column makes the projects table again: it copies the
# rows, drops the table and makes it from the copy. The drop runs the ON
# DELETE actions of the tables that point at projects, and so deletes their
# rows, unless foreign keys are off. SQLite does not turn them off in a
# transaction. So this migration turns them off before it opens its own.
class RenameEvidenceFilesToArtifacts < ActiveRecord::Migration[8.1]
  disable_ddl_transaction!

  def exec_migration(connection, direction)
    connection.disable_referential_integrity { connection.transaction { super } }
  end

  def change
    rename_table :evidence_files, :artifacts
    rename_index :artifacts, "index_evidence_files_on_session_and_sha256", "index_artifacts_on_session_and_sha256"
    rename_column :projects, :evidence_retention_days, :artifact_retention_days
  end
end
