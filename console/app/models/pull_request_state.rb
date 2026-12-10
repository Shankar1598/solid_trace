# frozen_string_literal: true

class PullRequestState < ApplicationRecord
  STATES = %w[open merged closed].freeze
  DONE = %w[merged closed].freeze
  SHORT_HASH = 7

  belongs_to :project

  validates :url, presence: true
  validates :state, inclusion: { in: STATES }, allow_nil: true

  scope :done, -> { where(state: DONE, error: nil).where.not(title: nil) }

  def self.url_key(pr)
    pr.to_s.strip.downcase.delete_suffix("/")
  end

  def self.answers(project, prs)
    keys = prs.map { |pr| url_key(pr) }.reject(&:empty?).uniq
    return {} if project.nil? || keys.empty?

    project.pull_request_states.where(url: keys).to_h { |row| [ row.url, row.answer ] }
  end

  def self.answer(project, pr)
    answers(project, [ pr ])[url_key(pr)]
  end

  def answer
    {
      "title" => title, "state" => state, "base" => base, "merge_commit" => merge_commit,
      "closed_at" => closed_at&.utc&.iso8601, "checked_at" => checked_at&.utc&.iso8601, "error" => error,
      "after_review" => after_review,
    }
  end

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

  def self.same_commit?(a, b)
    return false if a.to_s.size < SHORT_HASH || b.to_s.size < SHORT_HASH

    a.start_with?(b) || b.start_with?(a)
  end
end
