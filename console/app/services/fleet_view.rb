# frozen_string_literal: true

class FleetView
  include EventStoreView

  TIMEOUT_SECONDS = 10
  SPAN = "24h"
  MOST = 500

  attr_reader :organization

  def initialize(organization:)
    @organization = organization
  end

  def project
    organization.agent_project
  end

  def to_h
    return { on: false } unless project

    { on: true, event_store: event_store, rows: rows, more: more, questions_missing: questions_missing }
  end

  def rows
    all_rows.first(MOST)
  end

  def more
    all_rows.size > MOST || answer&.dig(:more) || false
  end

  def questions_missing
    answer&.dig(:questions_missing) || false
  end

  private

  def all_rows
    @all_rows ||= (run_rows + session_rows)
      .sort_by { |row| [ row[:state] == "waiting_on_person" ? 0 : 1, -Time.iso8601(row[:last]).to_f ] }
  end

  def run_rows
    sessions = Array(answer&.dig(:sessions)).group_by { |session| session["run_id"] }
    active_runs.map do |run|
      session = sessions[run["id"]]&.max_by { |s| Time.iso8601(s["last"]) }
      {
        kind: "run", id: run["id"], title: run["title"].to_s, person: nil, run: { id: run["id"], project: run["project"].presence },
        repository: run["repository"], folder: run["folder"], current_step: session&.dig("current_step"), task_list: session&.dig("task_list"),
        last: [ run["time"], session&.dig("last") ].compact.max_by { |time| Time.iso8601(time) },
        state: run["state"], reason: run["reason"], question: run["question"],
      }
    end
  end

  def session_rows
    active = active_runs.to_set { |run| run["id"] }
    own = Array(answer&.dig(:sessions)).reject { |session| active.include?(session["run_id"]) }
    AgentSessionsView.named_rows(own).map do |session|
      { kind: "agent_session", **session.slice("id", "title", "person", "run", "repository", "folder", "current_step", "task_list", "last").symbolize_keys }
    end
  end

  def active_runs
    Array(answer&.dig(:runs))
  end

  def answer
    event_store_answer("fleet") do
      runs = Dispatcher.on?(organization) ? read_runs : { "runs" => [] }
      active = runs["runs"].select { |run| run["active"] }
      sessions = read_sessions(active)
      {
        runs: active, sessions: sessions["agent_sessions"], questions_missing: runs["reports_missing"],
        more: sessions["more"] || (runs["more"] && active.size == runs["runs"].size),
      }
    end
  end

  def read_runs
    range = RunsView.range
    EventStore.runs!(project_id: project.id, from: range.from, to: range.to, waiting_reports: true, read_timeout: TIMEOUT_SECONDS)
  end

  def read_sessions(active)
    started = active.select { |run| run["executions"].to_i.positive? }.map { |run| run["id"] }
    range = AgentSessionsView.range(range: SPAN)
    EventStore.agent_sessions!(project_id: project.id, from: range.from, to: range.to, also_runs: started, read_timeout: TIMEOUT_SECONDS)
  end
end
