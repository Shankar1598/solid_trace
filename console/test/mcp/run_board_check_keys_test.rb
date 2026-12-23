# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class McpRunBoardCheckKeysTest < ActiveSupport::TestCase
  include McpTestHelper
  include RunDetailsHelper

  DISPATCHER = "http://10.100.0.3:8080"

  setup do
    @user = create(:user)
    @acme = create(:organization, slug: "acme", dispatcher_url: DISPATCHER)
    create(:organization_user, organization: @acme, user: @user, role: :member)
    @agent = create(:project, organization: @acme, name: "Agent sessions", slug: "agent-sessions", agent: true)
    travel_to Time.utc(2026, 11, 15, 12, 0, 0)
  end

  def stub_board(last_check)
    ticket = { id: "T1", title: "Dispatcher", stage: "review", fail_count: 0, contract_commits: [], test_commands: [ "go test ./dispatcher/" ],
               created_at: "2026-11-15T10:00:00Z", updated_at: "2026-11-15T10:20:00Z", last_check: last_check }
    stub_event_store_runs
    stub_request(:post, "#{EventStore.base_url}/api/#{@agent.id}/agent-sessions/by-id")
      .to_return(status: 200, headers: JSON_TYPE, body: { agent_sessions: [] }.to_json)
    stub_run_read(DISPATCHER, shared_run("task").merge("id" => "r1", "tickets" => [ ticket ]))
  end

  test "get_run gives a ticket's last check on a dirty tree with clean false, and with no name an empty name, as the spec and docs/mcp.md promise" do
    stub_board({ command: "go test ./dispatcher/", exit_status: 0, passed: true, started_at: "2026-11-15T10:19:00Z", head_commit: "abc" })

    got = call_tool(:get_run, user: @user, run: "r1")

    assert_not got.error?
    check = got.json.dig("board", "tickets", 0, "last_check")
    assert_equal [ "", false ], check.values_at("name", "clean"), "the Dispatcher leaves out name when empty and clean when false"
  end

  test "get_run keeps the name and the clean flag that the Dispatcher gives" do
    stub_board({ name: "unit", command: "go test ./dispatcher/", exit_status: 0, passed: true, started_at: "2026-11-15T10:19:00Z",
                 head_commit: "abc", clean: true })

    got = call_tool(:get_run, user: @user, run: "r1")

    assert_not got.error?, got.text
    check = got.json.dig("board", "tickets", 0, "last_check")

    assert_equal [ "unit", true ], check.values_at("name", "clean")
  end
end
