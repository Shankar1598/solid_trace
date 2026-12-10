# frozen_string_literal: true

require "test_helper"

class RenameEvidenceFilesToArtifactsTest < ActiveSupport::TestCase
  self.use_transactional_tests = false

  BEFORE = 20261202140000
  AFTER = 20261206100000
  OLD_TABLE = { "artifacts" => "evidence_files" }.freeze
  OLD_COLUMN = { "artifact_retention_days" => "evidence_retention_days" }.freeze
  ROWS = { "notifications" => { "monitor_id" => nil, "group_key" => nil } }.freeze

  test "the migration up and down keeps every row of every table" do
    with_own_database do |connection|
      ActiveRecord::Migration.suppress_messages { load Rails.root.join("db/schema.rb") }
      migrate(:down, BEFORE)
      fill(connection)
      before = rows(connection)

      migrate(:up, AFTER)
      assert connection.table_exists?("artifacts")
      assert_equal before, rows(connection)
      assert_empty connection.select_rows("PRAGMA foreign_key_check")

      migrate(:down, BEFORE)
      assert connection.table_exists?("evidence_files")
      assert_equal before, rows(connection)
    end
  end

  private

  def with_own_database
    Dir.mktmpdir do |dir|
      original = ActiveRecord::Base.connection_db_config
      config = ActiveRecord::DatabaseConfigurations::HashConfig.new("test", "primary", adapter: "sqlite3", database: File.join(dir, "migrate.sqlite3"))
      ActiveRecord::Base.establish_connection(config)
      yield ActiveRecord::Base.lease_connection
    ensure
      ActiveRecord::Base.establish_connection(original)
    end
  end

  def migrate(direction, version)
    ActiveRecord::Migration.suppress_messages do
      ActiveRecord::Base.connection_pool.migration_context.public_send(direction, version)
    end
  end

  def tables(connection)
    connection.tables - %w[schema_migrations ar_internal_metadata]
  end

  def fill(connection)
    connection.disable_referential_integrity do
      tables(connection).each do |table|
        row = connection.columns(table).to_h { |c| [ c.name, value(c) ] }.merge(ROWS.fetch(table, {}))
        connection.execute("INSERT INTO #{table} (#{row.keys.join(', ')}) VALUES (#{row.values.map { |v| connection.quote(v) }.join(', ')})")
      end
    end
    assert_empty connection.select_rows("PRAGMA foreign_key_check")
  end

  def value(column)
    case column.type
    when :integer, :float, :decimal then 1
    when :boolean then false
    when :datetime then "2026-12-06 12:00:00"
    when :date then "2026-12-06"
    when :json then "{}"
    else "x"
    end
  end

  def rows(connection)
    tables(connection).to_h do |table|
      columns = connection.columns(table).map(&:name).sort_by { |c| OLD_COLUMN.fetch(c, c) }
      [ OLD_TABLE.fetch(table, table), connection.select_rows("SELECT #{columns.join(', ')} FROM #{table}") ]
    end
  end
end
