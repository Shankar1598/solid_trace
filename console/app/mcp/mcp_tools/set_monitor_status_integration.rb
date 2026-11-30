# frozen_string_literal: true

module McpTools
  # Chooses the Organization's Monitor status Integration, as Settings →
  # Organization → Monitor status does, for an admin: the one Integration
  # that is told when the Organization's Monitors are not running, and when
  # they run again.
  class SetMonitorStatusIntegration < Base
    description "Chooses the Organization's Monitor status Integration. This Integration is told when the Organization's Monitors " \
                "are not running (a failed run, or runs held for 10 minutes), and when they run again. " \
                "It must be a Slack, PagerDuty or email Integration. list_integrations gives their ids and the current choice. " \
                "null chooses None. Each Monitor's own Integrations get none of these messages. Only an Organization admin can."
    writes!
    takes_organization
    argument :integration_id, { type: [ "integer", "null" ], description: "The Integration's id, or null for None." }, required: true

    def run
      raise ToolError, "Only an Organization admin can choose the Monitor status Integration." unless organization.admin?(user)

      organization.update!(monitor_status_integration_id: arguments[:integration_id])

      json({ organization: organization.slug, monitor_status_integration: MonitorStatusIntegration.of(organization) },
        link: links.organization_settings(organization))
    end
  end
end
