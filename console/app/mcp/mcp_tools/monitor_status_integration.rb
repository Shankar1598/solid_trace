# frozen_string_literal: true

module McpTools
  # An Organization's Monitor status Integration as the MCP tools answer it,
  # in the shape of list_integrations' entries, or nil for None.
  module MonitorStatusIntegration
    def self.of(organization)
      integration = organization.monitor_status_integration
      integration && IntegrationOptionSerializer.new(integration).as_json
    end
  end
end
