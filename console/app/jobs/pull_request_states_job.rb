# frozen_string_literal: true

class PullRequestStatesJob < ApplicationJob
  queue_as :default

  # A run that overlaps one still going is dropped. The lock expires after
  # duration, which also bounds the pause after a crashed run.
  limits_concurrency to: 1, key: "pull_request_states", duration: 10.minutes, on_conflict: :discard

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
        save(project, link, **state.to_h, error: e.message)
        stopped << link.adapter if e.stop?
      end
    end
  rescue EventStore::Unavailable, EventStore::Rejected => e
    Rails.logger.warn("PR states of Project #{project.id}: #{e.message}")
  end

  def review_record_links(project)
    rows = EventStore.review_records!(project_id: project.id, read_timeout: EVENT_STORE_TIMEOUT_SECONDS).fetch("review_records", [])
    rows.filter_map { |row| (link = Forge.link(row["pr"])) && [ link, row["pr"] ] }.uniq { |link, _| link.url }.to_h
  end

  def after_review(project, pr, adapter, link, merge_commit)
    head = PullRequestState.reviewed_head(review_record(project, pr))
    PullRequestState.after_review(head, head ? adapter.commits(link) : [], merge_commit: merge_commit)
  end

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
