# frozen_string_literal: true

# What each agent of an Organization works on now, as a member sees it on
# the Fleet page: a row for each Active Run, and a row for each Agent
# session of no Active Run with activity in the last 24 hours. A Run's row
# has the current step and the Agent tasks of its Agent session with the
# latest activity. The Runs that wait on a person come first, then the
# latest activity first. While the Factory is off, no Run is read, so the
# Agent sessions of Runs have rows of their own.
#
# The question, the current step and the Agent tasks of a row are text of an
# agent or a person: data, for a page to show as plain text.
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

    { on: true, event_store: event_store, rows: rows, more: more, questions_missing: questions_missing }
  end

  def rows
    all_rows.first(MOST)
  end

  # Whether MOST, or the limit of an EventStore read, left some rows out.
  def more
    all_rows.size > MOST || answer&.dig(:more) || false
  end

  # Whether EventStore could not read the questions of the Runs that wait on
  # a person, so that a row with no question does not show that it has none.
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
      runs = Dispatcher.on? ? read_runs : { "runs" => [] }
      active = runs["runs"].select { |run| run["active"] }
      sessions = read_sessions(active)
      {
        runs: active, sessions: sessions["agent_sessions"], questions_missing: runs["reports_missing"],
        # The Runs come Active first, so a limit left out an Active Run only
        # when each Run of the answer is Active.
        more: sessions["more"] || (runs["more"] && active.size == runs["runs"].size),
      }
    end
  end

  def read_runs
    range = RunsView.range
    EventStore.runs!(project_id: project.id, from: range.from, to: range.to, waiting_reports: true, read_timeout: TIMEOUT_SECONDS)
  end

  # The Agent sessions with activity in SPAN, and those of the Active Runs:
  # a Run can be Active with no activity in SPAN, as while it waits on a
  # person or its PR is open.
  def read_sessions(active)
    started = active.select { |run| run["executions"].to_i.positive? }.map { |run| run["id"] }
    range = AgentSessionsView.range(range: SPAN)
    EventStore.agent_sessions!(project_id: project.id, from: range.from, to: range.to, also_runs: started, read_timeout: TIMEOUT_SECONDS)
  end
end
