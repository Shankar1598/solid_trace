# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class McpRunOutcomeTest < ActiveSupport::TestCase
  include McpTestHelper
  include PrOutcomesHelper

  DISPATCHER = "http://10.100.0.3:8080"

  setup do
    @user = create(:user)
    @acme = create(:organization, slug: "acme", dispatcher_url: DISPATCHER)
    create(:organization_user, organization: @acme, user: @user, role: :member)
    agent = create(:project, organization: @acme, name: "Agent sessions", slug: "agent-sessions", agent: true)
    travel_to Time.utc(2026, 12, 22, 12, 0, 0)
    stub_request(:post, "#{EventStore.base_url}/api/#{agent.id}/agent-sessions/by-id")
      .to_return(status: 200, headers: JSON_TYPE, body: { agent_sessions: [] }.to_json)
  end

  def get_run(run)
    stub_run_read(DISPATCHER, run)
    got = call_tool(:get_run, user: @user, run: run["id"])
    assert_not got.error?, got.text
    got.json
  end

  def at(value)
    value && Time.iso8601(value)
  end

  %w[watching reverted declined unknown].each do |name|
    test "get_run gives the outcome row of a #{name} PR as the Dispatcher has it" do
      want = shared_outcome(name)

      answer = get_run(run_with_outcome(name))
      got = answer["outcome"]

      assert_kind_of Hash, got, "get_run has no outcome"
      assert_equal want.keys.sort, got.keys.sort
      %w[pr_id outcome final open_seconds people_commits].each do |field|
        if want[field].nil?
          assert_nil got[field], field
        else
          assert_equal want[field], got[field], field
        end
      end
      %w[recorded_at opened_at decided_at].each { |field| assert at(want[field]) == at(got[field]), "#{field} is #{got[field].inspect}" }
      assert_equal want["revert"].slice("state", "commit"), got["revert"].slice("state", "commit")
      assert at(want["revert"]["at"]) == at(got["revert"]["at"]), "revert.at is #{got["revert"]["at"].inspect}"
      event = answer["events"].last
      assert_equal [ "outcome_row", want["people_commits"] ], [ event["kind"], event["details"]["outcome.people_commits"] ]
    end
  end

  test "get_run gives a null outcome for a Run with none, and says which Runs have none" do
    got = get_run(shared_run("from_before"))

    assert_equal "merged", got.dig("run", "pr", "outcome")
    assert got.key?("outcome"), "get_run has no outcome"
    assert_nil got["outcome"]
    description = McpTools::GetRun.description
    %w[people_commits open_seconds not_merged watching].each { |word| assert_match word, description }
    assert_match(/\boutcome\b[^.]*\bnull\b[^.]*\bbefore\b/, description, "a PR that was decided before the upgrade has no row")
  end
end
