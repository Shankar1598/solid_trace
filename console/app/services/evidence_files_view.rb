# frozen_string_literal: true

# The Evidence files of an Organization by Agent session, as a member sees
# them on the Evidence files page: the limit Agent sessions with the
# newest uploads (at most MOST_SESSIONS), newest first, each with all its
# files in upload order, its facts from EventStore and its Review record.
# A session's facts are nil when EventStore cannot answer, or has not
# stored the session yet. review_records_known is false when EventStore
# cannot give the Review records: then a nil review_record says nothing.
class EvidenceFilesView
  include EventStoreView

  MOST_SESSIONS = 100

  def initialize(organization:, limit: MOST_SESSIONS)
    @organization = organization
    @limit = limit
  end

  def to_h
    { groups: groups, more: newest_uploads.size > limit, review_records_known: !records.nil?, event_store: event_store }
  end

  private

  attr_reader :organization, :limit

  def groups
    files = EvidenceFile.of_sessions(organization, session_ids).group_by { |file| file[:agent_session_id] }
    shown_newest_uploads.map do |id, newest_at|
      { session_id: id, session: sessions[id], review_record: records&.dig(id), newest_at: newest_at, files: files.fetch(id, []) }
    end
  end

  def records
    return @records if defined?(@records)

    @records = ReviewRecordsView.of_sessions(organization: organization, session_ids: session_ids)
  end

  # [session id, the time of its newest upload] pairs, the newest upload
  # first: one more than limit, for more.
  def newest_uploads
    @newest_uploads ||= organization.evidence_files.group(:agent_session_id)
      .order(Arel.sql("MAX(created_at) DESC"), agent_session_id: :desc)
      .limit(limit + 1).maximum(:created_at).to_a
  end

  # The pairs of the sessions that the page shows.
  def shown_newest_uploads
    newest_uploads.first(limit)
  end

  def session_ids
    shown_newest_uploads.map(&:first)
  end

  # The facts of each session that EventStore has, by its id. The page
  # names the person or the Run from person and run, as the Agent sessions
  # list does.
  def sessions
    @sessions ||= AgentSessionsView.named_rows(Array(answer&.dig("agent_sessions"))).to_h do |row|
      [ row["id"], { title: row["title"].presence, person: row["person"], run: row["run"], repository: row["repository"].presence, folder: row["folder"].presence } ]
    end
  end

  def answer
    project = organization.agent_project
    return nil if project.nil? || session_ids.empty?

    event_store_answer("Agent sessions") do
      EventStore.agent_sessions_by_id!(project_id: project.id, session_ids: session_ids, read_timeout: AgentSessionsView::TIMEOUT_SECONDS)
    end
  end
end
