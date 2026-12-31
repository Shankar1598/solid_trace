# frozen_string_literal: true

require "test_helper"

class TestRunsControllerTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper
  include TestRunAnswers

  setup do
    @organization = create(:organization, slug: "acme", test_runs_access: [ "all" ])
    @member = create(:user)
    @organization.organization_users.create!(user: @member, role: :member)
    @web = create(:project, organization: @organization, name: "Web", slug: "web")
    @theirs = create(:project, organization: create(:organization, slug: "theirs"), slug: "secret")
    travel_to Time.utc(2026, 4, 12, 1, 30)
    sign_in_as(@member)
  end

  test "the list shows the runs of the last 14 days, newest first" do
    lines = passed_part +
      passed_part(run_id: "nightly-0413", at: "2026-04-12T01:20:00Z") +
      passed_part(run_id: "old", at: "2026-03-29T00:00:00Z")
    stub_test_run_queries(@web, lines)

    test_runs = props(project_test_runs_path(@web, org_slug: "acme"), "TestRuns/Index", "test_runs")

    assert_equal %w[nightly-0413 nightly-0412], test_runs["runs"].pluck("id")
    assert_equal({ "available" => true }, test_runs["event_store"])
    assert_equal({ "state" => "passed", "done" => 1, "planned" => 1, "failed" => 0, "flaky" => 0, "parts_ended" => 1, "parts" => 1 },
      test_runs["runs"].first.slice("state", "done", "planned", "failed", "flaky", "parts_ended", "parts"))
    assert_requested(:post, "#{EventStore.base_url}/api/#{@web.id}/logs/query", times: 1) do |request|
      body = JSON.parse(request.body)
      body["from"] == "2026-03-28T01:30:00.000Z" && body["query"].include?('event in ("batch_started"')
    end
  end

  test "a table that EventStore cut is read again with half of its runs at a time" do
    lines = passed_part + passed_part(run_id: "nightly-0413")
    stub_request(:post, "#{EventStore.base_url}/api/#{@web.id}/logs/query").to_return do |request|
      query = JSON.parse(request.body).fetch("query")
      asked = lines.select { |line| query.scan(/run_id in \(([^)]*)\)/).all? { |(ids)| ids.include?(line["run_id"]) } }
      answer =
        if query.include?("first = min(time)") then table_of(activity_of(asked))
        elsif query.include?("count() by run_id") then table_of(asked.pluck("run_id").uniq.map { |id| { "run_id" => id } })
        else table_of(asked, truncated: asked.size > 3)
        end
      { status: 200, body: { table: answer }.to_json }
    end

    test_runs = props(project_test_runs_path(@web, org_slug: "acme"), "TestRuns/Index", "test_runs")

    assert_equal %w[nightly-0412 nightly-0413], test_runs["runs"].pluck("id").sort
    assert_equal [ "passed", "passed" ], test_runs["runs"].pluck("state")
  end

  test "a run that is too large for one Query is left out of the list, and its page says so" do
    lines = passed_part + passed_part(run_id: "large") + [ result_line(run_id: "large", title: "one more") ]
    stub_request(:post, "#{EventStore.base_url}/api/#{@web.id}/logs/query").to_return do |request|
      query = JSON.parse(request.body).fetch("query")
      asked = lines.select { |line| query.scan(/run_id (?:in|==) \(?([^)|]*)/).all? { |(ids)| ids.include?(line["run_id"]) } }
      answer =
        if query.include?("first = min(time)") then table_of(activity_of(asked))
        elsif query.include?("count() by run_id") then table_of(asked.pluck("run_id").uniq.map { |id| { "run_id" => id } })
        else table_of(asked, truncated: asked.size > 3)
        end
      { status: 200, body: { table: answer }.to_json }
    end

    assert_equal [ "nightly-0412" ], props(project_test_runs_path(@web, org_slug: "acme"), "TestRuns/Index", "test_runs")["runs"].pluck("id")

    page = props(project_test_run_path(@web, "large", org_slug: "acme", at: "2026-04-12T01:00:00.000Z"), "TestRuns/Show", "test_run")
    assert_nil page["run"]
    assert_match "more lines than one Query returns", page.dig("event_store", "error")
  end

  test "a run id can have a slash and a line break" do
    stub_test_run_queries(@web, passed_part(run_id: "feature/x\n12"))

    get "/acme/projects/web/test_runs/feature%2Fx%0A12"
    assert_redirected_to "/acme/projects/web/test_runs/feature%2Fx%0A12?at=2026-04-12T01%3A00%3A00.000Z"
    assert_equal "feature/x\n12", props("/acme/projects/web/test_runs/feature%2Fx%0A12?at=2026-04-12T01:00:00.000Z", "TestRuns/Show", "test_run").dig("run", "id")
    assert_requested(:post, "#{EventStore.base_url}/api/#{@web.id}/logs/query", at_least_times: 1) do |request|
      JSON.parse(request.body)["query"].include?('run_id == "feature/x\n12"')
    end
  end

  test "the page of a run reads only the time of the run, from the at of its URL" do
    stub_test_run_queries(@web, [ started_line, result_line("failed"), ended_line("failed") ])

    test_run = props(project_test_run_path(@web, "nightly-0412", org_slug: "acme", at: "2026-04-12T01:00:00.000Z"),
      "TestRuns/Show", "test_run")

    assert_equal "failed", test_run.dig("run", "state")
    assert_equal [ "adds an item" ], test_run.dig("run", "failed_cases").pluck("title")
    assert_requested(:post, "#{EventStore.base_url}/api/#{@web.id}/logs/query", times: 2) do |request|
      body = JSON.parse(request.body)
      body["from"] == "2026-04-12T00:00:00.000Z" && body["to"] == "2026-04-12T02:30:00.000Z" &&
        body["query"].include?('"nightly-0412"')
    end
  end

  test "the page of a run gets the other runs of the last 14 days after it shows" do
    stub_test_run_queries(@web, passed_part + passed_part(run_id: "nightly-0413", at: "2026-04-12T01:20:00Z"))
    path = project_test_run_path(@web, "nightly-0412", org_slug: "acme", at: "2026-04-12T01:00:00.000Z")

    assert_nil props(path, "TestRuns/Show", "other_runs")
    assert_equal [ { "id" => "nightly-0413", "started_at" => "2026-04-12T01:20:00.000Z" }, { "id" => "nightly-0412", "started_at" => "2026-04-12T01:00:00.000Z" } ],
      props(path, "TestRuns/Show", "other_runs", "X-Inertia-Partial-Component" => "TestRuns/Show", "X-Inertia-Partial-Data" => "other_runs")
    assert_requested(:post, "#{EventStore.base_url}/api/#{@web.id}/logs/query", times: 4)
  end

  test "with no at, the page finds the start of the run and puts it in the URL" do
    stub_test_run_queries(@web, passed_part)

    get project_test_run_path(@web, "nightly-0412", org_slug: "acme")

    assert_redirected_to project_test_run_path(@web, "nightly-0412", org_slug: "acme", at: "2026-04-12T01:00:00.000Z")
  end

  test "a run id that the Project does not have shows no run, and its quotes stay in the string" do
    asked = stub_request(:post, "#{EventStore.base_url}/api/#{@web.id}/logs/query")
      .to_return(status: 200, body: { table: table_of([ { "first" => nil } ]) }.to_json)

    test_run = props(project_test_run_path(@web, 'no"run', org_slug: "acme"), "TestRuns/Show", "test_run")

    assert_nil test_run["run"]
    assert_requested asked
    assert_requested(:post, "#{EventStore.base_url}/api/#{@web.id}/logs/query") do |request|
      JSON.parse(request.body)["query"].include?('run_id == "no\"run"')
    end
  end

  test "an EventStore that does not answer is said on the page" do
    stub_request(:post, "#{EventStore.base_url}/api/#{@web.id}/logs/query").to_return(status: 503, body: "")

    test_runs = props(project_test_runs_path(@web, org_slug: "acme"), "TestRuns/Index", "test_runs")

    assert_equal false, test_runs.dig("event_store", "available")
    assert_match "EventStore can't read the test runs", test_runs.dig("event_store", "error")
  end

  test "a person who is not in the access list has no menu entry and no page" do
    @organization.update!(test_runs_access: [])

    get project_test_runs_path(@web, org_slug: "acme")
    assert_response :not_found
    get project_test_run_path(@web, "nightly-0412", org_slug: "acme")
    assert_response :not_found
    get test_runs_path(org_slug: "acme")
    assert_redirected_to "/acme/issues"
    assert_equal false, props(projects_path(org_slug: "acme"), "Projects/Index", "test_runs_on")

    @organization.update!(test_runs_access: [ @member.email ])
    stub_test_run_queries(@web, passed_part)

    assert_equal true, props(project_test_runs_path(@web, org_slug: "acme"), "TestRuns/Index", "test_runs_on")
  end

  test "Test runs opens the Project that the person opened last, and another Organization's Project is not found" do
    stub_test_run_queries(@web, [])
    create(:project, organization: @organization, name: "Zed", slug: "zed")

    get project_test_runs_path(@web, org_slug: "acme")
    get test_runs_path(org_slug: "acme")

    assert_redirected_to project_test_runs_path(@web, org_slug: "acme")

    get project_test_runs_path(@theirs, org_slug: "acme")
    assert_response :not_found
  end

  private

  def props(path, component, key, headers = {})
    get path, headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest, **headers }
    assert_response :success
    assert_equal component, response.parsed_body["component"]
    response.parsed_body.dig("props", key)
  end
end
