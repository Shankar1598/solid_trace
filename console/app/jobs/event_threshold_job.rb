# frozen_string_literal: true

class EventThresholdJob < ApplicationJob
  queue_as :default

  EVENT_STORE_ATTEMPTS = 5

  limits_concurrency to: 1, key: ->(issue, *_args) { issue }, duration: 2.minutes

  retry_on EventStore::Unavailable, wait: :polynomially_longer, attempts: EVENT_STORE_ATTEMPTS do |job, error|
    issue = job.arguments.first
    Rails.logger.error("Gave up checking the event threshold of Issue #{issue.try(:id)}: #{error.message}")
  end

  def perform(issue)
    ConsoleSentry.notifying(issue.project.organization_id)
    IntegrationNotification.check_event_threshold(issue)
  end
end
