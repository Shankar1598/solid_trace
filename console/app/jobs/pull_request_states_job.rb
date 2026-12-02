# frozen_string_literal: true

# Every 10 minutes (config/recurring.yml): reads from its forge the state of
# each PR of each Agent Project's Review records, and keeps it in
# pull_request_states, for the Review records pages and the MCP server.
#
# It reads the PRs of the 500 PRs stored last (EventStore's limit) that a
# forge adapter knows (Forge.link), except those that are merged or closed
# already: a PR that opens again is not seen again. A Bitbucket PR is read
# only when the Agent Project has a Bitbucket token. A refusal sets the
# error of that PR's row. A rate limit, a forge failure or no answer stops
# that forge until the next run. One PR's failure never stops the others.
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
    links = review_record_links(project)
    done = project.pull_request_states.done.where(url: links.map(&:url)).pluck(:url).to_set
    adapters = {}
    stopped = Set.new
    links.each do |link|
      next if done.include?(link.url) || stopped.include?(link.adapter)

      adapter = adapters.fetch(link.adapter) { adapters[link.adapter] = link.adapter.for(project) }
      next unless adapter

      begin
        pr = adapter.read(link)
        save(project, link, **pr.to_h, checked_at: Time.current, error: nil)
      rescue Forge::ReadFailed => e
        save(project, link, error: e.message)
        stopped << link.adapter if e.stop?
      end
    end
  rescue EventStore::Unavailable, EventStore::Rejected => e
    Rails.logger.warn("PR states of Project #{project.id}: #{e.message}")
  end

  # The PRs of the Agent Project's Review records that a forge adapter
  # knows, each once.
  def review_record_links(project)
    rows = EventStore.review_records!(project_id: project.id, read_timeout: EVENT_STORE_TIMEOUT_SECONDS).fetch("review_records", [])
    rows.filter_map { |row| Forge.link(row["pr"]) }.uniq(&:url)
  end

  def save(project, link, **attributes)
    PullRequestState.upsert({ project_id: project.id, url: link.url, **attributes }, unique_by: %i[project_id url])
  end
end
