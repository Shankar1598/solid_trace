# frozen_string_literal: true

require "test_helper"

class MoveDispatcherUrlsToOrganizationsTest < ActiveSupport::TestCase
  self.use_transactional_tests = false

  BEFORE = 20261209120000
  AFTER = 20261210120000
  MOVED_COLUMNS = {
    "instance_settings" => %w[dispatcher_url dispatcher_webhook_url],
    "organizations" => %w[dispatcher_url dispatcher_webhook_url],
  }.freeze
  ROWS = { "notifications" => { "monitor_id" => nil, "group_key" => nil } }.freeze

  test "up and down keep every row of every table" do
    with_own_database do |connection|
      ActiveRecord::Migration.suppress_messages { load Rails.root.join("db/schema.rb") }
      migrate(:down, BEFORE)
      fill(connection)
      before = rows(connection)

      migrate(:up, AFTER)
      assert_equal before, rows(connection)
      assert_empty connection.select_rows("PRAGMA foreign_key_check")

      migrate(:down, BEFORE)
      assert_equal before, rows(connection)
      assert_empty connection.select_rows("PRAGMA foreign_key_check")
    end
  end

  test "up copies the instance's Dispatcher URLs into each Organization, and drops them from the instance" do
    with_own_database do |connection|
      ActiveRecord::Migration.suppress_messages { load Rails.root.join("db/schema.rb") }
      migrate(:down, BEFORE)
      connection.execute("INSERT INTO instance_settings (id, dispatcher_url, dispatcher_webhook_url, created_at, updated_at) " \
                         "VALUES (1, 'http://10.0.0.5:7600', 'https://factory.example.com', '2026-12-10', '2026-12-10')")
      %w[acme beta].each do |slug|
        connection.execute("INSERT INTO organizations (name, slug, created_at, updated_at) " \
                           "VALUES ('#{slug}', '#{slug}', '2026-12-10', '2026-12-10')")
      end

      migrate(:up, AFTER)

      assert_equal [ [ "acme", "http://10.0.0.5:7600", "https://factory.example.com" ],
                     [ "beta", "http://10.0.0.5:7600", "https://factory.example.com" ] ],
        connection.select_rows("SELECT slug, dispatcher_url, dispatcher_webhook_url FROM organizations ORDER BY slug")
      assert_not connection.column_exists?(:instance_settings, :dispatcher_url)
      assert_not connection.column_exists?(:instance_settings, :dispatcher_webhook_url)

      connection.execute("UPDATE organizations SET dispatcher_url = NULL, dispatcher_webhook_url = NULL WHERE slug = 'acme'")
      migrate(:down, BEFORE)

      assert_equal [ [ "http://10.0.0.5:7600", "https://factory.example.com" ] ],
        connection.select_rows("SELECT dispatcher_url, dispatcher_webhook_url FROM instance_settings")
      assert_not connection.column_exists?(:organizations, :dispatcher_url)
    end
  end

  test "up leaves each Organization with no Dispatcher URL when the instance has none" do
    with_own_database do |connection|
      ActiveRecord::Migration.suppress_messages { load Rails.root.join("db/schema.rb") }
      migrate(:down, BEFORE)
      connection.execute("INSERT INTO organizations (name, slug, created_at, updated_at) " \
                         "VALUES ('acme', 'acme', '2026-12-10', '2026-12-10')")

      migrate(:up, AFTER)

      assert_equal [ [ nil, nil ] ], connection.select_rows("SELECT dispatcher_url, dispatcher_webhook_url FROM organizations")
    end
  end

  private

  def with_own_database
    Dir.mktmpdir do |dir|
      original = ActiveRecord::Base.connection_db_config
      config = ActiveRecord::DatabaseConfigurations::HashConfig.new("test", "primary", adapter: "sqlite3",
        database: File.join(dir, "migrate.sqlite3"))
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
    when :datetime then "2026-12-10 12:00:00"
    when :date then "2026-12-10"
    when :json then "{}"
    else "x"
    end
  end

  def rows(connection)
    tables(connection).to_h do |table|
      columns = connection.columns(table).map(&:name) - MOVED_COLUMNS.fetch(table, [])
      [ table, connection.select_rows("SELECT #{columns.join(', ')} FROM #{table}") ]
    end
  end
end
