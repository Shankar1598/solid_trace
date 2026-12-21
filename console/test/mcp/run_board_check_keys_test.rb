# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class McpRunBoardCheckKeysTest < ActiveSupport::TestCase
  include McpTestHelper

  DISPATCHER = "http://10.100.0.3:8080"

  setup do
    @user = create(:user)
    @acme = create(:organization, slug: "acme", dispatcher_url: DISPATCHER)
    create(:organization_user, organization: @acme, user: @user, role: :member)
    @agent = create(:project, organization: @acme, name: "Agent sessions", slug: "agent-sessions", agent: true)
    travel_to Time.utc(2026, 11, 15, 12, 0, 0)
  end

  def stub_board(last_check)
    run = { "id" => "r1", "seq" => 3, "time" => "2026-11-15T11:00:00Z", "kind" => "execution_started", "run_kind" => "task",
            "state" => "running", "reason" => "", "project" => "checkout", "repository" => "bitbucket.org/acme/shop",
            "folder" => "web", "trigger" => "cli", "title" => "Fix the cart total",
            "actor" => { "kind" => "person", "id" => "7", "name" => "Ana" }, "pr" => { "url" => "", "outcome" => "" },
            "executions" => 1, "active" => true, "closed" => false }
    event = { "id" => "0190f0c0-0000-7000-8000-000000000001", "time" => "2026-11-15T10:00:00Z", "level" => "info",
              "message" => "Run r1: execution_started", "service" => "bitbucket.org/acme/shop",
              "attributes" => { "run.id" => "r1", "run.seq" => 1, "event.id" => "r1-1", "event.kind" => "execution_started",
                                "run.state" => "running", "run.reason" => "", "factory.project" => "checkout",
                                "repository" => "bitbucket.org/acme/shop", "folder" => "web", "actor.kind" => "person",
                                "actor.id" => "7", "actor.name" => "Ana", "run.base_branch" => "main", "file" => "runs/r1" } }
    stub_request(:get, "#{EventStore.base_url}/api/#{@agent.id}/runs/r1")
      .to_return(status: 200, body: { run: run, events: [ event ] }.to_json, headers: { "Content-Type" => "application/json" })
    ticket = { id: "T1", title: "Dispatcher", stage: "review", fail_count: 0, contract_commits: [], test_commands: [],
               last_check: last_check }
    stub_request(:get, "#{DISPATCHER}/api/v1/runs/r1")
      .to_return(status: 200, headers: { "Content-Type" => "application/json" },
        body: { id: "r1", memory: [], stage: "build", head_commit: "abc", active: true, tickets: [ ticket ] }.to_json)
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

    check = call_tool(:get_run, user: @user, run: "r1").json.dig("board", "tickets", 0, "last_check")

    assert_equal [ "unit", true ], check.values_at("name", "clean")
  end
end
