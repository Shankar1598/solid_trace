# frozen_string_literal: true

# The Artifacts of an Organization by Agent session, as a member sees
# them on the Artifacts page: the limit Agent sessions with the
# newest uploads (PAGE_SIZE when left out), newest first, each with all its
# files in upload order, its facts from EventStore and its Review record.
# With before, the page starts after that Cursor. older is the Cursor of
# the next page, nil on the last page.
# A session's facts are nil when EventStore cannot answer, or has not
# stored the session yet. review_records_known is false when EventStore
# cannot give the Review records: then a nil review_record says nothing.
class ArtifactsView
  include EventStoreView

  PAGE_SIZE = 20
  MOST_SESSIONS = 100

  CURSOR_TEXT = /\A(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{6}Z)_(\h{8}-\h{4}-\h{4}-\h{4}-\h{12})\z/

  Cursor = Data.define(:newest_at, :session_id) do
    def self.parse(text)
      match = CURSOR_TEXT.match(text.to_s) or return nil
      new(newest_at: Time.iso8601(match[1]), session_id: match[2].downcase)
    rescue ArgumentError
      nil
    end

    def to_s
      "#{newest_at.utc.strftime('%Y-%m-%dT%H:%M:%S.%6NZ')}_#{session_id}"
    end

    def stored_at
      newest_at.utc.strftime("%Y-%m-%d %H:%M:%S.%6N")
    end
  end

  # A session's newest upload as text that sorts as the time does.
  # EventStore writes created_at with six fraction digits, and a row that
  # Rails wrote leaves out a zero fraction. Padded, both compare exactly.
  NEWEST = "substr(MAX(created_at) || '.000000', 1, 26)"

  def initialize(organization:, limit: PAGE_SIZE, before: nil)
    @organization = organization
    @limit = limit
    @before = before
  end

  def to_h
    { groups: groups, older: older&.to_s, before_at: before&.newest_at, review_records_known: !records.nil?, event_store: event_store }
  end

  private

  attr_reader :organization, :limit, :before

  def groups
    files = Artifact.of_sessions(organization, session_ids).group_by { |file| file[:agent_session_id] }
    shown_newest_uploads.map do |id, newest_at|
      { session_id: id, session: sessions[id], review_record: records&.dig(id), newest_at: newest_at, files: files.fetch(id, []) }
    end
  end

  def older
    return nil if newest_uploads.size <= limit

    id, newest_at = shown_newest_uploads.last
    Cursor.new(newest_at: newest_at, session_id: id)
  end

  def records
    return @records if defined?(@records)

    @records = ReviewRecordsView.of_sessions(organization: organization, session_ids: session_ids)
  end

  def newest_uploads
    @newest_uploads ||= begin
      sessions = organization.artifacts.group(:agent_session_id)
      if before
        sessions = sessions.where("created_at <= ?", before.stored_at).having("#{NEWEST} < :at OR (#{NEWEST} = :at AND agent_session_id < :id)", at: before.stored_at, id: before.session_id)
      end
      sessions.order(Arel.sql("#{NEWEST} DESC"), agent_session_id: :desc).limit(limit + 1).maximum(:created_at).to_a
    end
  end

  def shown_newest_uploads
    newest_uploads.first(limit)
  end

  def session_ids
    shown_newest_uploads.map(&:first)
  end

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
