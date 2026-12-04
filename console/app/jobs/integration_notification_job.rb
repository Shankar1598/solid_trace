# frozen_string_literal: true

class IntegrationNotificationJob < ApplicationJob
  queue_as :default

  def perform(issue, newly_created)
    ConsoleSentry.notifying(issue.project.organization_id)
    IntegrationNotification.issue_received_event(issue, newly_created: newly_created)
    EventThresholdJob.perform_later(issue)
  end
end
