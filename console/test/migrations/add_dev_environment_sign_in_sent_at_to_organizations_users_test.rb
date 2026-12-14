# frozen_string_literal: true

require "test_helper"

class AddDevEnvironmentSignInSentAtToOrganizationsUsersTest < ActiveSupport::TestCase
  self.use_transactional_tests = false

  BEFORE = 20261214120000
  AFTER = 20261214130000
  MADE_AT = "2026-12-01 10:00:00.123456"

  test "up marks each sign-in token in the table as sent at the time it was made, so the default job keeps it" do
    with_own_database do |connection|
      ActiveRecord::Migration.suppress_messages { load Rails.root.join("db/schema.rb") }
      migrate(:down, BEFORE)
      connection.execute("INSERT INTO organizations (id, name, slug, created_at, updated_at) " \
                         "VALUES (1, 'acme', 'acme', '2026-12-01', '2026-12-01')")
      %w[signed_in other_token none].each.with_index(1) do |name, id|
        connection.execute("INSERT INTO users (id, email, created_at, updated_at) " \
                           "VALUES (#{id}, '#{name}@example.com', '2026-12-01', '2026-12-01')")
        connection.execute("INSERT INTO organizations_users (organization_id, user_id, created_at, updated_at) " \
                           "VALUES (1, #{id}, '2026-12-01', '2026-12-01')")
      end
      token(connection, id: 1, user: 1, scopes: Oauth::Scopes::SIGN_IN)
      token(connection, id: 2, user: 1, scopes: Oauth::Scopes::SIGN_IN_CHILDREN, parent: 1, made_at: "2026-12-02 10:00:00")
      token(connection, id: 3, user: 2, scopes: Oauth::Scopes::SIGN_IN.reverse)

      migrate(:up, AFTER)

      assert_equal [ [ 1, MADE_AT ], [ 2, nil ], [ 3, nil ] ],
        connection.select_rows("SELECT user_id, dev_environment_sign_in_sent_at FROM organizations_users ORDER BY user_id")

      migrate(:down, BEFORE)
      assert_not connection.column_exists?(:organizations_users, :dev_environment_sign_in_sent_at)
    end
  end

  private

  def token(connection, id:, user:, scopes:, parent: "NULL", made_at: MADE_AT)
    connection.execute("INSERT INTO api_tokens (id, name, token_digest, user_id, organization_id, parent_id, scopes, " \
                       "created_at, updated_at) VALUES (#{id}, 'Token', 'digest #{id}', #{user}, 1, #{parent}, " \
                       "'#{scopes.to_json}', '#{made_at}', '#{made_at}')")
  end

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
end
