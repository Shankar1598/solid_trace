# frozen_string_literal: true

# Every 10 minutes (config/recurring.yml): reads from its forge the title and
# the state of each PR of each Agent Project's Review records, and the PR's commits that
# no review saw, and keeps them in pull_request_states, for the Review
# records pages and the MCP server.
#
# It reads the PRs of the 500 PRs stored last (EventStore's limit) that a
# forge adapter knows (Forge.link), except those that are merged or closed
# already: a PR that opens again is not seen again, and a title that changes
# later is not read. A merged or closed PR with no title, from before
# Console kept it, is read one more time. The run that first sees
# a PR merged or closed also writes its last after_review. A Bitbucket PR is
# read only when the Agent Project has a Bitbucket token. A refusal sets the
# error of that PR's row, and a PR with an error is read again. A rate
# limit, a forge failure or no answer stops that forge until the next run.
# One PR's failure never stops the others.
# A run reads the forge again and writes the same rows, so a second run
# after a crash comes to the same rows.
class PullRequestStatesJob < ApplicationJob
  queue_as :default

  # A run that overlaps one still going is dropped. The lock expires after
  # duration, which also bounds the pause after a crashed run.
  limits_concurrency to: 1, key: "pull_request_states", duration: 10.minutes, on_conflict: :discard

  # How long a run waits for EventStore's list of the Review records.
  EVENT_STORE_TIMEOUT_SECONDS = 30

  def perform
    Project.where(agent: true).find_each { |project| refresh(project) }
  end

  private

  def refresh(project)
    prs = review_record_links(project)
    done = project.pull_request_states.done.where(url: prs.keys.map(&:url)).pluck(:url).to_set
    adapters = {}
    stopped = Set.new
    prs.each do |link, pr|
      next if done.include?(link.url) || stopped.include?(link.adapter)

      adapter = adapters.fetch(link.adapter) { adapters[link.adapter] = link.adapter.for(project) }
      next unless adapter

      begin
        state = { **adapter.read(link).to_h, checked_at: Time.current }
        save(project, link, **state, after_review: after_review(project, pr, adapter, link, state[:merge_commit]), error: nil)
      rescue Forge::ReadFailed => e
        # After a good read of the PR, a failed read of its commits keeps
        # the state that it read.
        save(project, link, **state.to_h, error: e.message)
        stopped << link.adapter if e.stop?
      end
    end
  rescue EventStore::Unavailable, EventStore::Rejected => e
    Rails.logger.warn("PR states of Project #{project.id}: #{e.message}")
  end

  # The PRs of the Agent Project's Review records that a forge adapter
  # knows, each once: {Forge::Link => the PR as EventStore gives it}.
  def review_record_links(project)
    rows = EventStore.review_records!(project_id: project.id, read_timeout: EVENT_STORE_TIMEOUT_SECONDS).fetch("review_records", [])
    rows.filter_map { |row| (link = Forge.link(row["pr"])) && [ link, row["pr"] ] }.uniq { |link, _| link.url }.to_h
  end

  # The commits of the PR that no review saw (PullRequestState.after_review),
  # from the head of the last review in the newest record of pr. The
  # commits are read only when the record has a reviewed head.
  def after_review(project, pr, adapter, link, merge_commit)
    head = PullRequestState.reviewed_head(review_record(project, pr))
    PullRequestState.after_review(head, head ? adapter.commits(link) : [], merge_commit: merge_commit)
  end

  # The newest Review record of pr, parsed; nil when EventStore no longer
  # has it.
  def review_record(project, pr)
    json = EventStore.review_record!(project_id: project.id, key: pr, read_timeout: EVENT_STORE_TIMEOUT_SECONDS)["record"]
    json && JSON.parse(json)
  rescue EventStore::NotFound
    nil
  end

  def save(project, link, **attributes)
    PullRequestState.upsert({ project_id: project.id, url: link.url, **attributes }, unique_by: %i[project_id url])
  end
end
