# frozen_string_literal: true

# The Review records of an Organization as a member sees them on the Review
# records page: the newest record of each PR that the Agent sessions of its
# Agent Project hold (ADR 0024), the PR stored last first, each with its
# round, its counts and how many earlier records its PR has. A record with
# no PR has its Agent session id as its key. Made here once, so that the
# page and the MCP server's list_review_records cannot drift.
class ReviewRecordsView
  include EventStoreView

  # How long Console waits for EventStore, in seconds.
  TIMEOUT_SECONDS = 10

  attr_reader :organization, :limit

  # How long the Agent sessions pages wait for the Review records of their
  # sessions, in seconds: the links are an extra, so a slow EventStore
  # costs the page little.
  SESSIONS_TIMEOUT_SECONDS = 3

  # The Review record of each Agent session of session_ids that has one,
  # for the links of the Agent sessions pages: {session id => {"id", "pr",
  # "round"}}, by the lowercase id. nil when EventStore cannot answer (also
  # an EventStore older than this read): then no one knows which sessions
  # have one.
  def self.of_sessions(organization:, session_ids:)
    project = organization.agent_project
    return {} if project.nil? || session_ids.empty?

    EventStore.session_review_records!(project_id: project.id, session_ids: session_ids, read_timeout: SESSIONS_TIMEOUT_SECONDS)
      .fetch("sessions", {})
  rescue EventStore::Unavailable, EventStore::Rejected => e
    Rails.logger.warn("Review records of Agent sessions: #{e.message}")
    nil
  end

  # limit is the most PRs, nil for EventStore's own limit (500), which the
  # page uses.
  def initialize(organization:, limit: nil)
    @organization = organization
    @limit = limit
  end

  def project
    organization.agent_project
  end

  def to_h
    return { on: false } unless project

    { on: true, event_store: event_store, rows: rows, more: more }
  end

  # A row for each PR: its newest record's key, id, place, PR ("" for
  # none), round, stored_at, title, findings, fixed, missed,
  # confirmations_not_given, earlier, and pr_state: the PR's title and state from its
  # forge (PullRequestState#answer), nil when no state is kept.
  def rows
    @rows ||= begin
      rows = Array(answer&.dig("review_records"))
      states = PullRequestState.answers(project, rows.map { |row| row["pr"] })
      rows.map { |row| row.merge("pr_state" => states[PullRequestState.url_key(row["pr"])]) }
    end
  end

  # Whether the limit left some PRs out of the rows.
  def more
    answer&.dig("more") || false
  end

  private

  def answer
    event_store_answer("Review records") do
      EventStore.review_records!(project_id: project.id, limit: limit, read_timeout: TIMEOUT_SECONDS)
    end
  end
end
