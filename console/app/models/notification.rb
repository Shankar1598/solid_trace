# frozen_string_literal: true

class Notification < ApplicationRecord
  belongs_to :integration
  belongs_to :issue, optional: true
  belongs_to :monitor, class_name: "LogMonitor", optional: true

  serialize :payload, coder: MessagePackCoder

  enum :status, {
    pending: 0,
    processing: 1,
    sent: 2,
    failed: 3,
    skipped: 4,
    refused: 5,
  }, prefix: true

  MAX_ATTEMPTS = 5

  MONITOR_RETRY_FOR = 6.hours

  scope :deliverable, -> {
    where(status: :pending)
      .or(where(status: :failed, attempts: ...MAX_ATTEMPTS).where.not(issue_id: nil))
      .or(where(status: :failed, issue_id: nil, created_at: MONITOR_RETRY_FOR.ago..))
  }

  scope :exhausted, -> {
    where(status: :failed, attempts: MAX_ATTEMPTS..).where.not(issue_id: nil)
      .or(where(status: :failed, issue_id: nil, created_at: ...MONITOR_RETRY_FOR.ago))
      .or(where(status: :refused))
  }

  scope :undelivered, -> { exhausted.or(where(status: :skipped)) }

  validate :one_subject

  def self.enqueue!(integration:, kind:, issue: nil, monitor: nil, group_key: nil, payload: {})
    create!(
      integration: integration,
      issue: issue,
      monitor: monitor,
      group_key: group_key,
      kind: kind,
      payload: payload,
      status: :pending
    )
  end

  def self.last_failure(integration)
    row = where(integration: integration, status: [ :failed, :refused ]).order(updated_at: :desc, id: :desc).first
    return if row.nil? || where(integration: integration, status: :sent).where("sent_at > ?", row.updated_at).exists?

    row
  end

  def retried?
    self.class.deliverable.exists?(id: id)
  end

  def self.pending_for(integration_id, cutoff_at = Time.current)
    deliverable.where(integration_id: integration_id)
      .where("created_at <= ?", cutoff_at)
      .order(:created_at)
  end

  def self.mark_rows(row_ids, status, error_message = nil)
    attrs = {
      status: statuses.fetch(status.to_s),
      updated_at: Time.current,
    }
    attrs[:sent_at] = Time.current if status.to_s == "sent"
    attrs[:processing_at] = Time.current if status.to_s == "processing"
    attrs[:error_message] = error_message

    rows = where(id: row_ids)
    rows.update_counters(attempts: 1) if status.to_s == "processing"
    rows.update_all(attrs)
  end

  private

  def one_subject
    if IntegrationNotification::MONITOR_STATUS_KINDS.include?(kind)
      errors.add(:base, "must be about the Organization's Monitors") unless issue_id.nil? && monitor_id.nil? && group_key.nil?
    elsif issue_id.nil? == monitor_id.nil?
      errors.add(:base, "must be about either an Issue or a Monitor")
    elsif monitor_id && group_key.nil?
      errors.add(:group_key, "must be set for a Monitor")
    elsif issue_id && !group_key.nil?
      errors.add(:group_key, "must be empty for an Issue")
    end
  end
end
