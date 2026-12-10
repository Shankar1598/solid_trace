# frozen_string_literal: true

class MonitorIntegration < ApplicationRecord
  belongs_to :monitor, class_name: "LogMonitor", inverse_of: :monitor_integrations
  belongs_to :integration

  validate :integration_of_the_monitors_organization
  before_destroy { monitor.resolve_groups_for(integration) }

  private

  def integration_of_the_monitors_organization
    return unless monitor && integration

    errors.add(:integration, "must belong to the Monitor's Organization") unless integration.organization_id == monitor.organization_id
  end
end
