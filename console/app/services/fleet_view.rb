# frozen_string_literal: true

class FleetView
  include EventStoreView

  TIMEOUT_SECONDS = 10
  SPAN = "24h"
  MOST = 500

  attr_reader :user, :organization

  def initialize(user:, organization:)
    @user = user
    @organization = organization
  end

  def project
    organization.agent_project
  end

  def to_h
    return { on: false } unless project

    { on: true, event_store: event_store, dispatcher: read.notice, rows: rows, more: more }
  end

  def rows
    all_rows.first(MOST)
  end

  def more
    all_rows.size > MOST || read.answer&.dig("more") || answer&.dig("more") || false
  end

  private

  def all_rows
    @all_rows ||= (run_rows + session_rows)
      .sort_by { |row| [ row[:state] == "waiting_on_person" ? 0 : 1, -Time.iso8601(row[:last]).to_f ] }
  end

  def run_rows
    by_run = agent_sessions.group_by { |session| session["run_id"] }
    active_runs.map do |run|
      session = by_run[run["id"]]&.max_by { |s| Time.iso8601(s["last"]) }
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
    own = agent_sessions.reject { |session| active.include?(session["run_id"]) }
    AgentSessionsView.named_rows(own).map do |session|
      { kind: "agent_session", **session.slice("id", "title", "person", "run", "repository", "folder", "current_step", "task_list", "last").symbolize_keys }
    end
  end

  def active_runs
    @active_runs ||= Array(read.answer&.dig("runs")).map { |row| RunRow.of(row) }
  end

  def agent_sessions
    Array(answer&.dig("agent_sessions"))
  end

  def read
    @read ||= DispatcherRead.of(user: user, organization: organization, needs: "more", limits: Dispatcher::SHORT) do |dispatcher|
      dispatcher.run_rows(active: true, limit: MOST)
    end
  end

  # The Agent sessions of EventStore: it also reads those of the Active Runs that started, however old.
  def answer
    event_store_answer("fleet") do
      started = active_runs.select { |run| run["executions"].to_i.positive? }.map { |run| run["id"] }
      range = AgentSessionsView.range(range: SPAN)
      EventStore.agent_sessions!(project_id: project.id, from: range.from, to: range.to, also_runs: started, read_timeout: TIMEOUT_SECONDS)
    end
  end
end
