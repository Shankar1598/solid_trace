# frozen_string_literal: true

class ReviewRecordsView
  include EventStoreView

  TIMEOUT_SECONDS = 10

  attr_reader :organization, :limit

  SESSIONS_TIMEOUT_SECONDS = 3

  def self.of_sessions(organization:, session_ids:)
    project = organization.agent_project
    return {} if project.nil? || session_ids.empty?

    EventStore.session_review_records!(project_id: project.id, session_ids: session_ids, read_timeout: SESSIONS_TIMEOUT_SECONDS)
      .fetch("sessions", {})
  rescue EventStore::Unavailable, EventStore::Rejected => e
    Rails.logger.warn("Review records of Agent sessions: #{e.message}")
    nil
  end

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

  def rows
    @rows ||= begin
      rows = Array(answer&.dig("review_records"))
      states = PullRequestState.answers(project, rows.map { |row| row["pr"] })
      rows.map { |row| row.merge("pr_state" => states[PullRequestState.url_key(row["pr"])]) }
    end
  end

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
