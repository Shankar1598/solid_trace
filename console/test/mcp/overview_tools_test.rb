# frozen_string_literal: true

require "test_helper"

# get_overview: an Organization's Overview, the sections its page shows.
class McpOverviewToolsTest < ActiveSupport::TestCase
  include McpTestHelper

  setup do
    @user = create(:user)
    @acme = create(:organization, slug: "acme")
    create(:organization_user, organization: @acme, user: @user, role: :member)
    @web = create(:project, organization: @acme, slug: "web")
    create(:project, organization: create(:organization, slug: "theirs"), slug: "secret")
    @overview_url = "#{EventStore.base_url}/overview"
    travel_to Time.utc(2026, 10, 2, 13, 0, 0)
  end

  def answer
    {
      has_logs: true, ingest_counts_since: "2026-09-01T00:00:00Z",
      band: {
        received: { logs: 40, bytes: 4000, bytes_on_wire: 1500, requests: 4 },
        unreadable_logs: 2, overloaded_requests: 0,
        kept: { logs: 38, bytes: 3000 }, dropped_by_transform: 0,
        stored: { logs: 38, bytes: 500, local_bytes: 500, bucket_bytes: 0, raw_bytes: 3500 },
        kept_counted_bytes: 3000, stored_counted_bytes: 500,
      },
      rates: {
        seconds: 600_000,
        logs: { average: 0.0001, peak: 12, peak_at: "2026-10-01T10:00:05Z" },
        bytes: { average: 0.01, peak: 900, peak_at: "2026-10-01T10:00:05Z" },
        requests: { average: 0.00001, peak: 2, peak_at: "2026-10-01T10:00:00Z" },
        last_five_minutes: { logs_per_second: 0.5 },
      },
    }
  end

  test "get_overview answers the band and rates of the Organization's Projects for a range, linking to the page" do
    asked = stub_request(:post, @overview_url)
      .with(body: { project_ids: [ @web.id ], from: "2026-09-26", to: "2026-10-02", include_storage: false }.to_json)
      .to_return(status: 200, body: answer.to_json)

    got = call_tool(:get_overview, user: @user, range: "7d")

    assert_not got.error?
    assert_requested asked
    assert_equal "7d", got.json.dig("range", "name")
    assert_equal({ "logs" => 40, "bytes" => 4000, "bytes_on_wire" => 1500, "requests" => 4 }, got.json.dig("band", "received"))
    assert_equal 6.0, got.json.dig("band", "ratio")
    assert_equal({ "average" => 0.0001, "peak" => 12, "peak_at" => "2026-10-01T10:00:05Z" }, got.json.dig("rates", "logs"))
    assert_equal "http://console.test/acme/overview?range=7d", got.link
  end

  test "get_overview answers the daily series and each Project" do
    days = [ {
      day: "2026-10-02", stored: { logs: 38, bytes: 500 }, received: { logs: 40, bytes: 4000 },
      logs_per_second: { average: 0.001, peak: 12, peak_at: "2026-10-02T10:00:05Z" },
      projects: [ { project_id: @web.id, received_logs: 40 } ],
    } ]
    projects = [ {
      project_id: @web.id, received: { logs: 40, bytes: 4000 }, stored: { logs: 38, bytes: 500 },
      kept_counted_bytes: 3000, stored_counted_bytes: 500,
      logs_per_second: { average: 0.001, peak: 12, peak_at: "2026-10-02T10:00:05Z" },
      all_days: { logs: 900, bytes: 9000, oldest_day: "2026-09-10" }, last_log_at: "2026-10-02T12:59:00Z",
      kept: { logs: 38, bytes: 3000 }, dropped_by_transform: 0,
    } ]
    source = { project_id: @web.id, service: "api", file: "app.log", logs: 30, bytes: 2000, dropped_by_transform: 0 }
    stub_request(:post, @overview_url).to_return(status: 200, body: answer.merge(days: days, projects: projects, sources: { by_logs: [ source ], by_bytes: [ source ] }).to_json)

    got = call_tool(:get_overview, user: @user)

    assert_not got.error?
    daily = got.json["daily"]
    assert_equal [ { "key" => "project-#{@web.id}", "name" => @web.name, "color" => 1, "project_ids" => [ @web.id ] } ], daily["series"]
    assert_equal({ "project-#{@web.id}" => 40 }, daily["days"].first["logs"])
    assert_equal [ 4000, 500 ], daily["days"].first.values_at("received_bytes", "stored_bytes")
    row = got.json["projects"].sole
    assert_equal [ "web", 40, 6.0, 1.0, "2026-09-10", false ], row.values_at("slug", "logs", "ratio", "share", "oldest_day", "stale")
    assert_equal({ "logs" => 900, "bytes" => 9000 }, row["all_days"])
    top = got.json.dig("sources", "by_logs").sole
    assert_equal [ "web", "api", "app.log", 30, 0.7895 ], [ top.dig("project", "slug"), *top.values_at("service", "file", "logs", "share") ]
  end

  test "get_overview answers what Today's volume, scaled to 30 days, would cost at other tools, with the prices' date" do
    band = answer[:band].merge(received: { logs: 1_000_000, bytes: 10**9, bytes_on_wire: 2**30, requests: 4 })
    projects = [ { project_id: @web.id, received: { logs: 1_000_000, bytes: 10**9 } } ]
    # Today's whole day, so the volume is 30 times it.
    rates = answer[:rates].merge(seconds: 86_400)
    stub_request(:post, @overview_url).to_return(status: 200, body: answer.merge(band: band, projects: projects, rates: rates).to_json)

    got = call_tool(:get_overview, user: @user)

    tools = got.json["other_tools"]
    assert_equal "2026-10-24", tools["checked_on"]
    assert_equal [ 1, true ], tools["volume"].values_at("days", "scaled")
    # 30 GB and 30 million Logs kept 30 days (the instance default); 30 GiB on the wire.
    assert_equal({ "datadog" => 115.5, "better_stack" => 4.5, "axiom" => 25.0 },
      tools["tools"].to_h { |t| [ t["key"], t["monthly_usd"] ] })
    assert_equal 3.6, tools.dig("egress", "monthly_usd")
  end

  test "get_overview answers Spans received and stored, in total and for each Project that has any" do
    @api = create(:project, organization: @acme, slug: "api", trace_retention_days: 3)
    spans = ->(received, stored) {
      { received: received, received_bytes: received * 100, stored: stored, stored_bytes: stored * 10,
        local_bytes: stored * 10, bucket_bytes: 0 }
    }
    projects = [
      { project_id: @web.id, received: { logs: 40, bytes: 4000 }, spans: spans.(70, 60) },
      { project_id: @api.id, received: { logs: 0, bytes: 0 }, spans: spans.(0, 0) }
    ]
    stub_request(:post, @overview_url).to_return(status: 200, body: answer.merge(spans: spans.(70, 60), projects: projects).to_json)

    got = call_tool(:get_overview, user: @user)

    assert_not got.error?, got.text
    assert_equal({ "received" => 70, "received_bytes" => 7000, "stored" => 60, "stored_bytes" => 600 },
      got.json["spans"].except("projects"))
    row = got.json.dig("spans", "projects").sole
    assert_equal [ "web", 70, 7000, 60, 600, 14, true ],
      row.values_at("slug", "received", "received_bytes", "stored", "stored_bytes", "retention_days", "retention_is_default")
  end

  test "get_overview answers what Today's Spans, scaled to 30 days, would cost at Datadog APM's list prices" do
    # Today's whole day: 2 million Spans in 10 GB from Web, kept 14 days (the
    # instance default); none from Api.
    @api = create(:project, organization: @acme, slug: "api")
    rates = answer[:rates].merge(seconds: 86_400)
    projects = [
      { project_id: @web.id, received: { logs: 0, bytes: 0 }, spans: { received: 2_000_000, received_bytes: 10 * 10**9 } },
      { project_id: @api.id, received: { logs: 0, bytes: 0 }, spans: { received: 0, received_bytes: 0 } }
    ]
    stub_request(:post, @overview_url).to_return(status: 200, body: answer.merge(rates: rates, projects: projects).to_json)

    apm = call_tool(:get_overview, user: @user).json.dig("other_tools", "apm")

    assert_equal [ "https://www.datadoghq.com/pricing/list/", "2026-10-27" ], apm.values_at("url", "checked_on")
    assert_equal({ "spans" => 60_000_000, "bytes" => 300 * 10**9, "hosts" => 1 }, apm["volume"])
    # One APM host at $36, (300 − 150 included) GB × $0.10, and every Span
    # indexed 15 days (the shortest ≥ 14): (60M − 1M included) × $2.55 / M.
    assert_equal 201.45, apm["monthly_usd"]
    assert_equal 36.0, apm["per_host_usd"]
  end

  test "get_overview is Today by default, and says when EventStore can't answer" do
    stub_request(:post, @overview_url).with(body: hash_including(from: "2026-10-02")).to_raise(Errno::ECONNREFUSED)

    got = call_tool(:get_overview, user: @user)

    assert_not got.error?
    assert_equal false, got.json.dig("event_store", "available")
    assert_nil got.json["band"]
    assert_equal "http://console.test/acme/overview", got.link
  end

  test "get_overview refuses a range it doesn't know and an Organization that isn't yours" do
    assert call_tool(:get_overview, user: @user, organization: "theirs").error?
    assert call_tool(:get_overview, user: @user, range: "1y").error?
  end

  test "the server instructions name get_overview" do
    assert_includes McpServer::INSTRUCTIONS, "get_overview"
  end
end
