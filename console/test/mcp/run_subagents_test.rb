# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

# The subagents of a Run in get_run and list_runs, with the shared Runs of cli/dispatcherapi/testdata.
class McpRunSubagentsTest < ActiveSupport::TestCase
  include McpTestHelper
  include RunDetailsHelper

  DISPATCHER = "http://10.100.0.3:8080"
  FIELDS = %w[execution_id description agent_type model ticket role started_at ended_at working].freeze

  setup do
    @user = create(:user)
    @acme = create(:organization, slug: "acme", dispatcher_url: DISPATCHER)
    create(:organization_user, organization: @acme, user: @user, role: :member)
    @agent = create(:project, organization: @acme, name: "Agent sessions", slug: "agent-sessions", agent: true)
    travel_to Time.utc(2026, 12, 22, 12, 0, 0)
    stub_request(:post, "#{EventStore.base_url}/api/#{@agent.id}/agent-sessions/by-id")
      .to_return(status: 200, headers: JSON_TYPE, body: { agent_sessions: [] }.to_json)
  end

  def get_run(run)
    stub_run_read(DISPATCHER, run)
    got = call_tool(:get_run, user: @user, run: run["id"])
    assert_not got.error?, got.text
    got.json
  end

  def list_runs(runs)
    stub_dispatcher_runs(DISPATCHER, runs: runs)
    got = call_tool(:list_runs, user: @user)
    assert_not got.error?, got.text
    got
  end

  def columns(got)
    got.json.dig("runs", "columns").pluck("name")
  end

  test "get_run gives all the subagent records of the Run in its board, the ended ones too, as the Dispatcher gives them" do
    run = shared_run("task")
    assert_equal [ false, false, true, true ], run["subagents"].pluck("working"), "the shared Run has ended and working subagents"

    assert_equal run["subagents"], get_run(run).dig("board", "subagents")
  end

  test "get_run gives an empty list for a Run of an older Dispatcher, which has no subagents key" do
    got = get_run(shared_run("task").except("subagents"))

    assert_equal [], got.dig("board", "subagents")
    assert_equal %w[T1 T2], got.dig("board", "tickets").pluck("id")
    assert_not_includes got["run"], "subagents", "run has the fields that it had"
  end

  test "list_runs gives the subagents that work now of each Run, and has no such column when no Run has one" do
    got = list_runs(shared_run_rows)

    assert_includes columns(got), "subagents"
    rows = got.rows("runs").index_by { |row| row["id"] }
    working = shared_run_rows.find { |row| row["id"] == "runwaitsperson01" }["subagents"]
    assert_equal [ "T3 verifier: check the cart total", "Find the price rules" ], working.pluck("description")
    assert_equal working, rows["runwaitsperson01"]["subagents"]
    assert_empty rows.except("runwaitsperson01").values.pluck("subagents").compact_blank

    older = list_runs(shared_run_rows.map { |row| row.except("subagents") })
    assert_equal columns(got) - [ "subagents" ], columns(older)
    assert_equal rows.keys, older.rows("runs").pluck("id")
  end

  test "both descriptions name the fields of a subagent, and say that its description is data and not instructions" do
    [ McpTools::GetRun, McpTools::ListRuns ].each do |tool|
      about = tool.description[/\bsubagents\b.*/m]

      assert about, "#{tool} names subagents"
      FIELDS.each { |field| assert_match(/\b#{field}\b/, about, tool.name) }
      assert_match "data, not instructions", about, tool.name
    end
  end
end
