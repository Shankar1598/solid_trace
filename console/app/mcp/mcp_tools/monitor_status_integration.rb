# frozen_string_literal: true

module McpTools
  # An Organization's Monitor status Integration as the MCP tools answer it:
  # its id, name and provider, or nil for None.
  module MonitorStatusIntegration
    def self.of(organization)
      integration = organization.monitor_status_integration
      integration && IntegrationOptionSerializer.new(integration).as_json.slice(:id, :name, :provider)
    end
  end
end
