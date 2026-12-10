# frozen_string_literal: true

class MonitorStatusJob < ApplicationJob
  queue_as :default

  def perform
    now = Time.current
    told = LogMonitor.where.not(not_running_told_integration_id: nil).select(:organization_id)
    Organization.where.not(monitor_status_integration_id: nil).or(Organization.where(id: told)).find_each do |organization|
      IntegrationNotification.monitor_status(organization, now)
    end
  end
end
