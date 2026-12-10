# frozen_string_literal: true

module McpTools
  module MonitorStatusIntegration
    def self.of(organization)
      integration = organization.monitor_status_integration
      integration && IntegrationOptionSerializer.new(integration).as_json
    end
  end
end
