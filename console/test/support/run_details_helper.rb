# frozen_string_literal: true

require_relative "dispatcher_runs_helper"

# Answers GET /api/v1/runs/{id} as the Dispatcher does.
module RunDetailsHelper
  include DispatcherRunsHelper

  # A Go test of cli/dispatcherapi reads the same file, so these Runs have the Dispatcher's real shape.
  RUN_DETAILS = Rails.root.join("../cli/dispatcherapi/testdata/run-details.json")
  JSON_TYPE = { "Content-Type" => "application/json" }.freeze
  STEP_COLUMNS = { "cloned" => "cloned_at", "setup returned" => "setup_at", "shell ready" => "ready_at" }.freeze
  PLACE = %w[account vm form attach shell root_shell herdr_via].freeze

  # name is task (a taken-over Run), environment (a dev environment) or from_before (a Closed Run from before
  # the Dispatcher recorded the detail).
  def shared_run(name)
    JSON.parse(RUN_DETAILS.read).fetch(name)
  end

  def run_read(url, id)
    %r{\A#{Regexp.escape("#{url}/api/v1/runs/#{id}")}(\?.*)?\z}
  end

  # As the Dispatcher does, it gives the detail only to a read with detail=1.
  def stub_run_read(url, run)
    run = JSON.parse(run.to_json)
    stub_request(:get, run_read(url, run.fetch("id"))).to_return do |request|
      asked = request.uri.query_values&.dig("detail") == "1"
      { status: 200, headers: JSON_TYPE, body: (asked ? run : run.except("detail")).to_json }
    end
  end

  def stub_no_run(url, id)
    stub_request(:get, run_read(url, id))
      .to_return(status: 404, headers: JSON_TYPE, body: { error: "no Run #{id} in this Organization" }.to_json)
  end

  # A Dispatcher from before the detail ignores detail=1.
  def stub_old_run_read(url, id, version: "v0.35.1")
    stub_request(:get, run_read(url, id)).to_return(status: 200, headers: JSON_TYPE,
      body: { id: id, state: "done", project: "shop", prompt: "Fix it", title: "Fix it", organization: "acme",
              started_by: { id: "7", name: "Ana" }, created_at: "2026-10-01T10:00:00Z", active: true, url: "" }.to_json)
    stub_request(:get, "#{url}/api/v1/status").to_return(status: 200, headers: JSON_TYPE,
      body: { version: version, solidtrace: { url: "http://console.test", token_active: true } }.to_json)
  end

  # The queries of the reads of one Run that Console sent. Each must have a token of the user for the Organization.
  def assert_run_reads(url, id, queries, user:, organization:)
    sent = []
    assert_requested(:get, run_read(url, id), times: queries.size) do |request|
      token = Oauth::ConsoleToken.find_live(request.headers["Authorization"].to_s.delete_prefix("Bearer "))
      sent << (request.uri.query_values || {})
      token && token.user == user && token.organization == organization
    end
    assert_equal queries, sent.last(queries.size)
  end

  # The Run that the Dispatcher has after these run events, as its tables keep it. summary has the names of RunRow.
  def run_after(summary, events)
    summary = JSON.parse(summary.to_json)
    events = JSON.parse(events.to_json).map { |e| e.slice("time", "level", "message").merge(e["attributes"].except("file")) }
    latest = ->(name) { events.filter_map { |e| e[name].presence }.last }
    base_branch = summary["base_branch"] || latest["run.base_branch"]
    row = summary.slice("id", "state", "reason", "active", "closed", "machine_kind", "vm", "project", "repository", "folder", "trigger", "title")
      .merge("kind" => summary["run_kind"], "base_branch" => base_branch, "started_by" => summary["actor"], "pr_url" => summary.dig("pr", "url"),
        "pr_outcome" => summary.dig("pr", "outcome"), "execution_count" => summary["executions"], "last_event_at" => summary["time"],
        "last_event_estimated" => false, "stage" => "", "ticket_count" => 0, "tickets_done" => 0, "url" => "")
    { "id" => summary["id"], "state" => summary["state"], "kind" => summary["run_kind"], "base_branch" => base_branch,
      "model" => latest["run.model"], "effort" => latest["run.effort"], "project" => summary["project"], "prompt" => summary["title"],
      "title" => summary["title"], "organization" => "acme", "started_by" => summary["actor"].slice("id", "name"),
      "created_at" => events.first["time"], "reason" => summary["reason"].presence, "executions" => executions_after(events).presence,
      "active" => summary["active"].presence, "url" => "",
      "detail" => { "row" => row, "sessions" => events.filter_map { |e| e["agent.session_id"].presence }.uniq,
                    "reports" => reports_after(events), "events_missing" => events.first["run.seq"] - 1, "events" => events,
                    "outcome" => nil } }.compact
  end

  private

  def executions_after(events)
    executions = {}
    events.each do |e|
      next unless (id = e["execution.id"].presence)

      execution = executions[id] ||= { "id" => id, "state" => "dispatched", "dispatched_at" => e["time"], "form" => "headless" }
      PLACE.each { |name| execution[name] = e["execution.#{name}"] if e["execution.#{name}"].present? }
      person = { "kind" => "person", "id" => e["actor.id"], "name" => e["actor.name"] }
      case e["event.kind"]
      when "take_over"
        execution.merge!("form" => "interactive", "taken_over_by" => person)
      when "execution_started"
        execution.merge!("state" => "running", "started_at" => e["time"], "logs_project" => e["logs.project"])
        execution["taken_over_by"] = person if execution["form"] == "interactive"
      when "start_step"
        execution[STEP_COLUMNS.fetch(e["step.name"])] = e["time"]
      when "machine_lost"
        execution.merge!("state" => "ended", "ended_at" => e["time"], "end_reason" => "the machine was lost",
          "machine_lost" => e["machine_lost.reason"])
      when "execution_ended"
        execution.merge!("state" => "ended", "ended_at" => e["time"], "end_reason" => e["execution.reason"],
          "exit_code" => e["execution.exit_code"]&.to_i)
      end
    end
    executions.values.map(&:compact)
  end

  def reports_after(events)
    reports = events.select { |e| e["event.kind"] == "report" }.index_by { |e| e["execution.id"] }.values.map do |e|
      { "execution_id" => e["execution.id"].to_s, "session_id" => e["agent.session_id"].to_s, "at" => e["time"],
        "outcome" => e["report.outcome"], "summary" => e["report.summary"].to_s, "question" => e["report.question"].presence,
        "cause_report" => e["report.cause_report"].presence, "checks" => e["report.checks"].presence,
        "artifacts" => e["report.artifacts"].presence, "delivered_messages" => 0 }
    end
    reports.each_with_index.map { |r, i| i == reports.size - 1 ? r : r.except("checks") }
      .map { |r| r.compact.merge("at" => r["at"]) }
  end
end
