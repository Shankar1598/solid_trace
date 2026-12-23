# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class McpMachineToolsTest < ActiveSupport::TestCase
  include McpTestHelper
  include DispatcherMachinesHelper

  DISPATCHER = "http://10.100.0.3:8080"

  setup do
    @user = create(:user)
    @acme = create(:organization, slug: "acme", dispatcher_url: DISPATCHER)
    create(:organization_user, organization: @acme, user: @user, role: :member)
  end

  test "list_machines gives each VM with its state and its Run, and links to the page" do
    stub_dispatcher_machines(DISPATCHER)

    got = call_tool(:list_machines, user: @user)

    assert_not got.error?, got.text
    rows = got.rows("machines").index_by { |row| row["vm"] }
    assert_equal shared_machines.pluck("vm"), rows.keys
    assert_equal({ "vm" => "env-ana-runtakenover0001", "purpose" => "environment", "state" => "in_use", "error" => nil,
                   "machine_kind" => "dev-us-east1", "zone" => "us-east1-b", "created_at" => "2026-12-22T09:31:00Z",
                   "run" => "runtakenover0001", "run_title" => "Dev environment on dev-us-east1 from main", "run_state" => "taken_over", "person" => "Ana",
                   "branch" => "main", "project" => "shop", "run_started_at" => "2026-12-22T09:30:00Z",
                   "link" => "http://console.test/acme/runs/runtakenover0001" }, rows["env-ana-runtakenover0001"])
    assert_equal [ "failed", "the zone has no capacity" ], rows["env-ben-runenvironment02"].values_at("state", "error")
    assert_equal({ "vm" => "agent-standard-2", "purpose" => "agent", "state" => "idle", "machine_kind" => "standard" }, rows["agent-standard-2"].compact)
    assert_not_includes got.json, "runner_error"
    assert_equal "http://console.test/acme/machines", got.link
  end

  test "list_machines says that idle VMs are missing when the Runner does not answer" do
    stub_dispatcher_machines(DISPATCHER, machines: shared_machines.first(1), runner_error: "connection refused")

    got = call_tool(:list_machines, user: @user)

    assert_equal 1, got.rows("machines").size
    assert_equal "Idle VMs are missing: the Dispatcher could not read the machines from its Runner (connection refused).", got.json["runner_error"]
  end

  test "list_machines asks for an upgrade of an older Dispatcher" do
    stub_dispatcher_with_no_machines(DISPATCHER)

    got = call_tool(:list_machines, user: @user)

    assert got.error?
    assert_equal "The Dispatcher needs an upgrade: The Dispatcher at #{DISPATCHER} is v0.36.0. " \
                 "This tool needs the release with the Machines page, or a later one.", got.text
  end

  test "list_machines is a read-only tool that is there only while the Factory is on" do
    assert McpTools::ListMachines.read_only?
    assert_includes listed_tools.pluck(:name), "list_machines"

    @acme.update!(dispatcher_url: nil)
    assert_not_includes listed_tools.pluck(:name), "list_machines"
  end
end
