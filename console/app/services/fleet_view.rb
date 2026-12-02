# frozen_string_literal: true

# What each agent of an Organization works on now, as a member sees it on
# the Fleet page: a row for each Active Run, and a row for each Agent
# session of no Active Run with activity in the last 24 hours. A Run's row
# has the current step of its Agent session with the latest activity. The
# Runs that wait on a person come first, then the latest activity first.
# While the Factory is off, no Run is read, so the Agent sessions of Runs
# have rows of their own.
#
# The question and the current step of a row are text of an agent or a
# person: data, for a page to show as plain text.
class FleetView
  include EventStoreView

  # How long Console waits for each read of EventStore, in seconds.
  TIMEOUT_SECONDS = 10
  # An Agent session of no Active Run has a row with activity in this span.
  SPAN = "24h"
  # The most rows. Each EventStore read gives at most as many.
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

    { on: true, event_store: event_store, rows: rows, more: more }
  end

  def rows
    all_rows.first(MOST)
  end

  # Whether MOST, or the limit of an EventStore read, left some rows out.
  def more
    all_rows.size > MOST || answer&.dig(:more) || false
  end

  private

  def all_rows
    @all_rows ||= (run_rows + session_rows)
      .sort_by { |row| [ row[:state] == "waiting_on_person" ? 0 : 1, -Time.iso8601(row[:last]).to_f ] }
  end

  def run_rows
    sessions = Array(answer&.dig(:run_sessions)).group_by { |session| session["run_id"] }
    active_runs.map do |run|
      session = sessions[run["id"]]&.max_by { |s| Time.iso8601(s["last"]) }
      {
        kind: "run", id: run["id"], title: run["title"].to_s, person: nil, run: { id: run["id"], project: run["project"].presence },
        repository: run["repository"], folder: run["folder"], current_step: session&.dig("current_step"),
        last: [ run["time"], session&.dig("last") ].compact.max_by { |time| Time.iso8601(time) },
        state: run["state"], reason: run["reason"], question: run["question"],
      }
    end
  end

  def session_rows
    active = active_runs.to_set { |run| run["id"] }
    own = Array(answer&.dig(:sessions)).reject { |session| active.include?(session["run_id"]) }
    AgentSessionsView.named_rows(own).map do |session|
      { kind: "agent_session", **session.slice("id", "title", "person", "run", "repository", "folder", "current_step", "last").symbolize_keys }
    end
  end

  def active_runs
    Array(answer&.dig(:runs))
  end

  def answer
    event_store_answer("fleet") do
      runs = Dispatcher.on? ? read_runs : { "runs" => [] }
      active = runs["runs"].select { |run| run["active"] }
      day = read_sessions(SPAN)
      {
        runs: active, sessions: day["agent_sessions"], run_sessions: run_sessions(active, day["agent_sessions"]),
        # The Runs come Active first, so a limit left out an Active Run only
        # when each Run of the answer is Active.
        more: day["more"] || (runs["more"] && active.size == runs["runs"].size),
      }
    end
  end

  # The Agent sessions of the Active Runs. A Run can be Active with no
  # activity in SPAN, as while it waits on a person or its PR is open: only
  # then, a second read gives the Agent sessions of Runs of the last 30 days.
  def run_sessions(active, sessions)
    started = active.select { |run| run["executions"].to_i.positive? }.map { |run| run["id"] }
    return sessions if (started - sessions.map { |session| session["run_id"] }).empty?

    sessions + read_sessions(RunsView::DEFAULT_SPAN, run: "run")["agent_sessions"]
  end

  def read_runs
    range = RunsView.range
    EventStore.runs!(project_id: project.id, from: range.from, to: range.to, waiting_reports: true, read_timeout: TIMEOUT_SECONDS)
  end

  def read_sessions(span, run: nil)
    range = AgentSessionsView.range(range: span)
    EventStore.agent_sessions!(project_id: project.id, from: range.from, to: range.to, run: run, read_timeout: TIMEOUT_SECONDS)
  end
end
