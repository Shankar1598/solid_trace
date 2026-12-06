# frozen_string_literal: true

require "test_helper"

# list_transactions and get_transaction: a Project's Transactions and one
# Transaction's breakdown, as the Performance pages show them.
class McpPerformanceToolsTest < ActiveSupport::TestCase
  include McpTestHelper
  include PerformanceAnswers

  setup do
    @user = create(:user)
    @acme = create(:organization, slug: "acme")
    create(:organization_user, organization: @acme, user: @user, role: :member)
    @api = create(:project, organization: @acme, name: "Api", slug: "api")
    create(:project, organization: create(:organization, slug: "theirs"), slug: "secret")
    travel_to Time.utc(2026, 10, 2, 12, 0, 0)
  end

  test "list_transactions answers Performance over the last day, linking to the page" do
    asked = stub_transactions(@api, from: "2026-10-01T12:00:00.000Z", to: "2026-10-02T12:00:00.000Z")

    got = call_tool(:list_transactions, user: @user, project: "api")

    assert_not got.error?
    assert_requested asked
    assert_performance(got.json.merge("transactions" => got.rows("transactions")), span: "24h", environment: nil)
    assert_equal [ 2, false ], got.json.values_at("total", "more")
    assert_equal "http://console.test/acme/projects/api/performance?range=24h", got.link
  end

  test "list_transactions gives at most limit rows, with the total of the range, and limit is at most 1000" do
    stub_transactions(@api, from: "2026-10-01T12:00:00.000Z", to: "2026-10-02T12:00:00.000Z")

    got = call_tool(:list_transactions, user: @user, project: "api", limit: 1)

    assert_equal [ "OrdersController#show" ], got.rows("transactions").pluck("name")
    assert_equal [ 2, true ], got.json.values_at("total", "more")
    assert_equal %w[name label sampled throughput_per_minute p50_us p95_us p99_us error_rate time_consumed_us previous change],
      got.json.dig("transactions", "columns").pluck("name")
    assert call_tool(:list_transactions, user: @user, project: "api", limit: 1001).error?
  end

  test "list_transactions gives 50 rows when limit is left out, and more is false when the limit leaves none out" do
    stub_transactions(@api, from: "2026-10-01T12:00:00.000Z", to: "2026-10-02T12:00:00.000Z", transactions: named(60))

    got = call_tool(:list_transactions, user: @user, project: "api")

    assert_equal [ 50, 60, true ], [ got.rows("transactions").size, *got.json.values_at("total", "more") ]

    stub_transactions(@api, from: "2026-10-01T12:00:00.000Z", to: "2026-10-02T12:00:00.000Z", transactions: named(2))

    got = call_tool(:list_transactions, user: @user, project: "api", limit: 2)

    assert_equal [ 2, 2, false ], [ got.rows("transactions").size, *got.json.values_at("total", "more") ]
  end

  test "list_transactions says more when EventStore gave its most names, as it does not say that it cut them" do
    stub_transactions(@api, from: "2026-10-01T12:00:00.000Z", to: "2026-10-02T12:00:00.000Z", transactions: named(1000))

    got = call_tool(:list_transactions, user: @user, project: "api", limit: 1000)

    assert_equal [ 1000, 1000, true ], [ got.rows("transactions").size, *got.json.values_at("total", "more") ]
    assert_match(/1000 means 1000 or more/, McpTools::ListTransactions.description)
  end

  test "list_transactions keeps a long name whole, as get_transaction takes it" do
    name = "GET /#{"a" * 600}"
    stub_transactions(@api, from: "2026-10-01T12:00:00.000Z", to: "2026-10-02T12:00:00.000Z", transactions: [ { name: name, sampled: 1 } ])

    got = call_tool(:list_transactions, user: @user, project: "api")

    assert_equal name, got.rows("transactions").first["name"]
    assert_equal "#{name[0, McpTools::Table::CELL_CHARS]}…", got.rows("transactions").first["label"]
  end

  test "list_transactions reads one environment over a range" do
    asked = stub_transactions(@api, from: "2026-09-25T12:00:00.000Z", to: "2026-10-02T12:00:00.000Z", environment: "production")

    got = call_tool(:list_transactions, user: @user, project: "api", range: "7d", environment: "production")

    assert_requested asked
    assert_equal "production", got.json["environment"]
    assert_equal "http://console.test/acme/projects/api/performance?environment=production&range=7d", got.link
  end

  test "get_transaction answers a Transaction's breakdown, linking to its page" do
    asked = stub_transaction(@api, "OrdersController#show", from: "2026-10-01T12:00:00.000Z", to: "2026-10-02T12:00:00.000Z")

    got = call_tool(:get_transaction, user: @user, project: "api", name: "OrdersController#show")

    assert_not got.error?
    assert_requested asked
    assert_transaction(got.json)
    assert_equal "http://console.test/acme/projects/api/performance/transaction?name=OrdersController%23show&range=24h", got.link
  end

  test "another Organization's Project and an unavailable EventStore are tool errors" do
    got = call_tool(:list_transactions, user: @user, organization: "theirs", project: "secret")
    assert got.error?

    stub_request(:post, "#{EventStore.base_url}/api/#{@api.id}/transaction").to_return(status: 503, body: "")
    got = call_tool(:get_transaction, user: @user, project: "api", name: "OrdersController#show")
    assert got.error?
    assert_match "EventStore", got.text
  end

  private

  # count Transaction names as EventStore answers them.
  def named(count)
    Array.new(count) { |index| { name: "Job#{index}", sampled: 1 } }
  end
end
