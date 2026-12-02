# frozen_string_literal: true

# The state of one PR of an Agent Project's Review records, as its forge
# gave it the last time that PullRequestStatesJob read it: open, merged or
# closed (Bitbucket's DECLINED and SUPERSEDED are closed). A row with an
# error and no state is a PR that the forge refused on each read.
class PullRequestState < ApplicationRecord
  STATES = %w[open merged closed].freeze
  # The states that do not change: the job does not read these PRs again,
  # so it does not see a PR that opens again.
  DONE = %w[merged closed].freeze

  belongs_to :project

  validates :url, presence: true
  validates :state, inclusion: { in: STATES }, allow_nil: true

  scope :done, -> { where(state: DONE) }

  # The url of a PR's row: the PR as the Review record has it, in lower
  # case and with no "/" at the end, so that the same PR has one row.
  def self.url_key(pr)
    pr.to_s.strip.downcase.delete_suffix("/")
  end

  # The answer of each PR of prs that has a row: {url_key => answer}.
  def self.answers(project, prs)
    keys = prs.map { |pr| url_key(pr) }.reject(&:empty?).uniq
    return {} if project.nil? || keys.empty?

    project.pull_request_states.where(url: keys).to_h { |row| [ row.url, row.answer ] }
  end

  # The answer of one PR, nil when it has no row.
  def self.answer(project, pr)
    answers(project, [ pr ])[url_key(pr)]
  end

  # What the pages and the MCP server show of the row.
  def answer
    {
      "state" => state, "base" => base, "merge_commit" => merge_commit,
      "closed_at" => closed_at&.utc&.iso8601, "checked_at" => checked_at&.utc&.iso8601, "error" => error,
    }
  end
end
