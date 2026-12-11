# frozen_string_literal: true

module McpTools
  class ListArtifacts < Base
    DEFAULT_LIMIT = ArtifactsView::PAGE_SIZE

    description <<~TEXT.squish
      Lists an Organization's Artifacts: the screenshots, videos, HTML pages and Markdown text files that agents uploaded to
      prove their PRs, by Agent session, as the Artifacts page shows them. The Agent session with the newest upload
      comes first, at most limit Agent sessions, each with all its files in upload order, the oldest first. Each Agent
      session has session_id, session (its title, person or Run, repository and folder; null when EventStore cannot give
      them), review_record (id, pr and round of its Review record; null when it has none, or when review_records_known is false), newest_at (the time of its
      newest upload), link (its Agent session page) and files. Each file has id, caption, content_type (image/png,
      image/jpeg, image/webp, image/gif, video/mp4, video/webm, text/html or text/markdown), byte_size, uploaded_by, created_at (the
      upload time), changed_at (the time of the last change of its caption or file; null when none), changed_by (the person who made
      the last change, or whose Run did; null when none), deleted_at (the time Artifact
      Retention or a person deleted it; null when it is not deleted), deleted_by (the person who deleted it; null when Artifact Retention
      deleted it), chapters (the chapter markers of an
      MP4 video: start_ms and title of each, in order; null when it has none) and link (its page).
      more is true when the limit left some Agent sessions out, and then next_before is the before that gives the next ones
      (null on the last page). review_records_known is false when EventStore cannot give the Review records. event_store says whether EventStore gave the facts of the
      Agent sessions, and if not, why. get_artifact reads one file, with the text of a Markdown file or an HTML page.
    TEXT
    read_only!
    takes_organization
    argument :limit, { type: "integer", minimum: 1, maximum: ArtifactsView::MOST_SESSIONS,
                       description: "The most Agent sessions in the answer, #{DEFAULT_LIMIT} when left out." }
    argument :before, { type: "string",
                        description: "The next_before of an earlier answer: lists the Agent sessions after the ones that answer gave." }

    def run
      view = ArtifactsView.new(organization: organization, limit: limit, before: before).to_h
      sessions = view[:groups].map do |group|
        files = group[:files].map { |file| file.except(:agent_session_id).merge(link: links.artifact(organization, file[:id])) }
        group.merge(link: links.agent_session(organization, group[:session_id]), files: files)
      end
      json({ agent_sessions: sessions, more: !view[:older].nil?, next_before: view[:older], review_records_known: view[:review_records_known], event_store: view[:event_store] }.as_json, link: links.artifacts(organization))
    end

    private

    def before
      return nil if arguments[:before].blank?

      ArtifactsView::Cursor.parse(arguments[:before]) or
        raise ToolError, "before must be the next_before of an earlier list_artifacts answer."
    end

    def limit
      given = arguments[:limit] || DEFAULT_LIMIT
      return given if given.is_a?(Integer) && given.between?(1, ArtifactsView::MOST_SESSIONS)

      raise ToolError, "limit must be a whole number from 1 to #{ArtifactsView::MOST_SESSIONS}."
    end
  end
end
