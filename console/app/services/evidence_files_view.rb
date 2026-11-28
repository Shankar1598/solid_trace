# frozen_string_literal: true

# The Evidence files of an Organization by Agent session, as a member sees
# them on the Evidence files page: the LIMIT Agent sessions with the
# newest uploads, newest first, each with all its files in upload order,
# its facts from EventStore and its Review record. A session's facts are
# nil when EventStore cannot answer, or has not stored the session yet.
class EvidenceFilesView
  include EventStoreView

  LIMIT = 100

  def initialize(organization:)
    @organization = organization
  end

  def to_h
    { groups: groups, more: newest.size > LIMIT, event_store: event_store }
  end

  private

  attr_reader :organization

  def groups
    files = organization.evidence_files.where(agent_session_id: session_ids).includes(:uploaded_by_user)
      .order(:created_at, :id).group_by(&:agent_session_id)
    records = ReviewRecordsView.of_sessions(organization: organization, session_ids: session_ids) || {}
    newest.first(LIMIT).map do |id, newest_at|
      { session_id: id, session: sessions[id], review_record: records[id], newest_at: newest_at, files: files.fetch(id, []).map(&:listed) }
    end
  end

  # [session id, the time of its newest upload], newest first: one more
  # than LIMIT, for more.
  def newest
    @newest ||= organization.evidence_files.group(:agent_session_id)
      .order(Arel.sql("MAX(created_at) DESC"), agent_session_id: :desc)
      .limit(LIMIT + 1).maximum(:created_at).to_a
  end

  def session_ids
    newest.first(LIMIT).map(&:first)
  end

  # The facts of each session that EventStore has, by its id.
  def sessions
    @sessions ||= AgentSessionsView.named_rows(Array(answer&.dig("agent_sessions"))).to_h do |row|
      [ row["id"], { title: row["title"].presence, who: who(row), repository: row["repository"].presence, folder: row["folder"].presence } ]
    end
  end

  # The person or the Run of a session, as the Agent sessions list names it
  # (whoText).
  def who(row)
    run = row["run"]
    return run[:project] ? "Run #{run[:id]} (#{run[:project]})" : "Run #{run[:id]}" if run

    row.dig("person", :name) || "Unknown"
  end

  def answer
    project = organization.agent_project
    return nil if project.nil? || session_ids.empty?

    event_store_answer("Agent sessions") do
      EventStore.agent_sessions_by_id!(project_id: project.id, session_ids: session_ids, read_timeout: AgentSessionsView::TIMEOUT_SECONDS)
    end
  end
end
