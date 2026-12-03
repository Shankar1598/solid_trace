# frozen_string_literal: true

module McpTools
  # The Review records of an Organization, as its Review records page lists
  # them (ReviewRecordsView): the newest record of each PR, at most limit.
  class ListReviewRecords < Base
    include AgentSessionTool

    DEFAULT_LIMIT = 50
    MOST = 200

    description <<~TEXT.squish
      Lists an Organization's Review records: the record that the open-pr and update-pr skills end a PR's session with,
      of each review run, each finding with every decision on it, and the problems that the reviews missed. It reads
      them from the Agent sessions in the Agent Project, as the Review records page lists them: one row for each PR,
      its newest record (the highest round), the PR stored last first, at most limit rows. Each row has key (the PR, or
      the Agent session id of a record with no PR), id, pr ("" when no PR opened, local:<path> in local mode), round,
      stored_at, title (of the record's first session), findings, fixed, missed (found by a person, an agent or a test
      run, not by a reviewer), confirmations_not_given, earlier (how many older records the PR has), session_id,
      pr_state, and a link to its page. pr_state is the PR's state on its forge (Bitbucket Cloud or GitHub), as Console
      read it at most 10 minutes ago: title (the PR's title; null before the first read that kept it), state (open, merged or closed; null before the first good read), base (the target
      branch), merge_commit (the full hash, of a merged PR only), closed_at (the time of the merge or the close),
      checked_at (the last good read), error (the last failed read, null after a good read) and after_review (null
      before the first read). after_review gives the PR's commits that no review saw: status known with commits (each
      with hash, at and subject, oldest first) after reviewed_head, the head of the record's last review, with no merge
      commit; head_not_in_pr when the PR no longer has reviewed_head (a rebase or a force-push after the review), with
      no commits; or no_reviewed_head when the record has no head (a CLI before v0.27.2), with no commits. pr_state is
      null when Console keeps no state of the PR. more is true when the limit left some PRs out. get_review_record reads one
      record, with its findings in pages.
    TEXT
    read_only!
    takes_organization
    argument :limit, { type: "integer", minimum: 1, maximum: MOST, description: "The most PRs in the rows, #{DEFAULT_LIMIT} when left out." }

    def run
      agent_project
      view = ReviewRecordsView.new(organization: organization, limit: limit)
      rows = view.rows
      require_event_store!(view)

      records = rows.map do |row|
        row.slice("key", "id", "pr", "round", "stored_at", "title", "findings", "fixed", "missed", "confirmations_not_given", "earlier",
          "session_id", "pr_state").merge("link" => links.review_record(organization, key: row["key"]))
      end
      json({ review_records: records, more: view.more }, link: links.review_records(organization))
    end

    private

    def limit
      given = arguments[:limit] || DEFAULT_LIMIT
      return given if given.is_a?(Integer) && given.between?(1, MOST)

      raise ToolError, "limit must be a whole number from 1 to #{MOST}."
    end
  end
end
