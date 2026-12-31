# frozen_string_literal: true

require "test_helper"

class McpTestRunToolsTest < ActiveSupport::TestCase
  include McpTestHelper
  include TestRunAnswers

  setup do
    @user = create(:user)
    @acme = create(:organization, slug: "acme", test_runs_access: [ "all" ])
    create(:organization_user, organization: @acme, user: @user, role: :member)
    @web = create(:project, organization: @acme, name: "Web", slug: "web")
    create(:project, organization: create(:organization, slug: "theirs"), slug: "secret")
    travel_to Time.utc(2026, 4, 12, 1, 30)
  end

  test "list_test_runs lists the runs, searched by id and cut at limit, with their links" do
    stub_test_run_queries(@web, passed_part + passed_part(run_id: "nightly-0413", at: "2026-04-12T01:20:00Z") +
      passed_part(run_id: "manual-7"))

    got = call_tool(:list_test_runs, user: @user, project: "web", search: "NIGHT", limit: 1)

    assert_not got.error?, got.text
    row = got.rows("runs").sole
    assert_equal [ "nightly-0413", "passed", 1, 1 ], row.values_at("id", "state", "done", "planned")
    assert_equal "http://console.test/acme/projects/web/test_runs/nightly-0413?at=2026-04-12T01%3A20%3A00.000Z", row["link"]
    assert_equal [ 2, true ], got.json.values_at("total", "more")
    assert_equal "http://console.test/acme/projects/web/test_runs", got.link
  end

  test "a run id with a slash is listed and read, with its link" do
    stub_test_run_queries(@web, passed_part(run_id: "feature/x-12"))
    link = "http://console.test/acme/projects/web/test_runs/feature%2Fx-12?at=2026-04-12T01%3A00%3A00.000Z"

    assert_equal link, call_tool(:list_test_runs, user: @user, project: "web").rows("runs").sole["link"]
    assert_equal link, call_tool(:get_test_run, user: @user, project: "web", run_id: "feature/x-12").link
  end

  test "get_test_run reads one run with its parts and failed cases, at most 100 of them" do
    failed = Array.new(101) { |index| result_line("failed", title: "case #{index}") }
    stub_test_run_queries(@web, [ started_line(planned: 101), *failed, ended_line("failed", planned: 101) ])

    got = call_tool(:get_test_run, user: @user, project: "web", run_id: "nightly-0412")

    assert_not got.error?, got.text
    assert_equal [ "failed", 101 ], got.json.values_at("state", "failed")
    assert_equal "ended", got.json.dig("parts", 0, "state")
    assert_equal 100, got.json["failed_cases"].size
    assert_equal({ "failed_cases" => 1 }, got.json["omitted"])
    assert_equal "http://console.test/acme/projects/web/test_runs/nightly-0412?at=2026-04-12T01%3A00%3A00.000Z", got.link
  end

  test "the tools refuse a person who is not in the access list" do
    @acme.update!(test_runs_access: [])

    [ call_tool(:list_test_runs, user: @user, project: "web"), call_tool(:get_test_run, user: @user, project: "web", run_id: "nightly-0412") ].each do |got|
      assert got.error?
      assert_match "organization.test_runs_access", got.text
    end
  end

  test "an unknown run, another Organization's Project and an unavailable EventStore are tool errors" do
    stub_request(:post, "#{EventStore.base_url}/api/#{@web.id}/logs/query")
      .to_return(status: 200, body: { table: table_of([ { "first" => nil } ]) }.to_json)

    got = call_tool(:get_test_run, user: @user, project: "web", run_id: "nope")
    assert got.error?
    assert_equal "No test run nope in web. list_test_runs lists them.", got.text

    assert call_tool(:list_test_runs, user: @user, organization: "theirs", project: "secret").error?

    stub_request(:post, "#{EventStore.base_url}/api/#{@web.id}/logs/query").to_return(status: 503, body: "")
    got = call_tool(:list_test_runs, user: @user, project: "web")
    assert got.error?
    assert_match "EventStore", got.text
  end
end
