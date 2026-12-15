# frozen_string_literal: true

module McpTools
  class ListSettingsHistory < Base
    include SettingsTool

    description "Lists who confirmed the capture notice of the Organization, when, and for which captured " \
                "repositories, newest first: the Confirms table of Settings → Agent sessions. Each member can read " \
                "it. Empty while Agent sessions are off."
    read_only!
    takes_organization
    argument :limit, { type: "integer", description: "How many confirms, 1 to 100. #{AgentSessionsSettings::CONFIRMATIONS_SHOWN} when left out." }

    def run
      limit = arguments[:limit] || AgentSessionsSettings::CONFIRMATIONS_SHOWN
      raise ToolError, "limit must be a whole number from 1 to 100." unless limit.is_a?(Integer) && limit.between?(1, 100)

      json({ organization: organization.slug, confirmations: registry.history(limit: limit) },
        link: links.agent_session_settings(organization))
    end
  end
end
