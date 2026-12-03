# frozen_string_literal: true

# The title and the state of one PR of an Agent Project's Review records, as
# its forge gave them the last time that PullRequestStatesJob read it: open, merged or
# closed (Bitbucket's DECLINED and SUPERSEDED are closed). A row with an
# error and no state is a PR that the forge refused on each read.
#
# after_review is the PR's commits that no review saw, from the same read
# (PullRequestState.after_review), null before the first read.
class PullRequestState < ApplicationRecord
  STATES = %w[open merged closed].freeze
  # The states that do not change: the job does not read these PRs again,
  # so it does not see a PR that opens again.
  DONE = %w[merged closed].freeze
  # The fewest characters of a hash that compare with a full hash.
  SHORT_HASH = 7

  belongs_to :project

  validates :url, presence: true
  validates :state, inclusion: { in: STATES }, allow_nil: true

  # A PR with an error is read again, so that a failed read of its commits
  # in the run that first saw it merged or closed is not its last. So is a
  # PR with no title: its last read was before Console kept the title.
  scope :done, -> { where(state: DONE, error: nil).where.not(title: nil) }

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
      "title" => title, "state" => state, "base" => base, "merge_commit" => merge_commit,
      "closed_at" => closed_at&.utc&.iso8601, "checked_at" => checked_at&.utc&.iso8601, "error" => error,
      "after_review" => after_review,
    }
  end

  # The head of the last review of a Review record (its JSON, parsed): of
  # the runs in reviews that have a head, the head of the one with the
  # latest start. nil when no run has a head: a record from a CLI before
  # v0.27.2.
  def self.reviewed_head(record)
    head = at = nil
    Array(record.is_a?(Hash) ? record["reviews"] : nil).each do |review|
      next unless review.is_a?(Hash) && review["head"].is_a?(String) && review["head"].present?

      start = begin
        Time.iso8601(review["start"].to_s)
      rescue ArgumentError
        Time.at(0)
      end
      head, at = review["head"], start if head.nil? || start > at
    end
    head
  end

  # The after_review of a PR: its commits (Forge::Commit, oldest first)
  # after reviewed_head, oldest first. It leaves out each commit with more
  # than one parent (a merge of the target branch into the PR's branch),
  # and the PR's own merge_commit, which Bitbucket lists with the PR's
  # commits. status is "known"; "head_not_in_pr" when the commits no longer
  # have reviewed_head (a rebase or a force-push after the review); or
  # "no_reviewed_head" when the record has none. There is no fallback by
  # date.
  def self.after_review(reviewed_head, commits, merge_commit: nil)
    return { "status" => "no_reviewed_head", "reviewed_head" => nil, "commits" => [] } if reviewed_head.nil?

    at = commits.index { |commit| same_commit?(commit.sha, reviewed_head) }
    return { "status" => "head_not_in_pr", "reviewed_head" => reviewed_head, "commits" => [] } if at.nil?

    later = commits.drop(at + 1).reject { |commit| commit.parents.size > 1 || same_commit?(commit.sha, merge_commit) }
    { "status" => "known", "reviewed_head" => reviewed_head,
      "commits" => later.map { |commit| { "hash" => commit.sha, "at" => commit.at.utc.iso8601, "subject" => commit.subject } } }
  end

  # True when the hashes a and b name the same commit: one starts with the
  # other, and each has SHORT_HASH characters or more.
  def self.same_commit?(a, b)
    return false if a.to_s.size < SHORT_HASH || b.to_s.size < SHORT_HASH

    a.start_with?(b) || b.start_with?(a)
  end
end
