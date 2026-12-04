# frozen_string_literal: true

module Notifiers
  class EmailNotifier
    def initialize(integration, kind:, issues: [], message: nil, previous_assignee_name: nil, new_assignee_name: nil)
      @integration = integration
      @kind = kind
      @issues = issues
      @message = message
      @previous_assignee_name = previous_assignee_name
      @new_assignee_name = new_assignee_name
    end

    def call
      recipients = @integration.recipients
      raise NotConfigured, "No recipients" if recipients.blank?

      mail(recipients).deliver_later
    end

    private

    def mail(recipients)
      case @kind
      when IntegrationNotification::ISSUE_CREATED
        IssueMailer.batch_notify(@issues, recipients)
      when IntegrationNotification::THRESHOLD_REACHED
        IssueMailer.notify(@issues.first, recipients)
      when IntegrationNotification::ASSIGNMENT_CHANGED
        IssueMailer.assignment_updated(
          @issues.first,
          recipients,
          previous_assignee_name: @previous_assignee_name,
          new_assignee_name: @new_assignee_name
        )
      when *IntegrationNotification::MESSAGE_KINDS
        MonitorMailer.notify(@message.to_h, recipients)
      else
        raise ArgumentError, "Unknown notification kind: #{@kind.inspect}"
      end
    end
  end
end
