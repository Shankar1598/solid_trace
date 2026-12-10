# frozen_string_literal: true

class AddIngestCursorAtToMonitors < ActiveRecord::Migration[8.1]
  def change
    add_column :monitors, :ingest_cursor_at, :datetime

    up_only do
      execute "UPDATE monitors SET ingest_cursor_at = COALESCE(last_run_at, updated_at) WHERE ingest_cursor IS NOT NULL"
    end
  end
end
