# frozen_string_literal: true

module McpTools
  class ListSettings < Base
    include SettingsTool

    description "Lists the settings that an admin changes in Console's Settings pages, with the current value of " \
                "each. A row has key (dotted, such as agent_sessions.artifact_retention_days), scope " \
                "(organization, agent_sessions or instance), type (integer, string, string_list, boolean or " \
                "secret), min and max of an integer, nullable, a description, role (who can change it), " \
                "can_change (whether you can), and needs_confirm (true when a change needs the person's yes, " \
                "which update_setting takes as confirmed). value is the current value. A secret has " \
                "secret_state, set, unset or unreadable, never its value. Give key to read one setting, or scope " \
                "to read one group. The instance scope is the install's, so it takes no Organization: only an " \
                "instance admin with an API token that no Organization limits reads it. update_setting changes a " \
                "setting. Read-only facts, such as the PR states, have can_change false."
    read_only!
    takes_organization
    argument :scope, { type: "string", enum: SettingsRegistry::SCOPES, description: "Only the settings of this scope." }
    argument :key, { type: "string", description: "Only this setting, such as organization.slug." }

    def run
      scope = arguments[:scope].presence
      raise ToolError, "scope must be one of #{SettingsRegistry::SCOPES.join(', ')}." if scope && !scope.in?(SettingsRegistry::SCOPES)

      rows = arguments[:key].present? ? [ registry.get(arguments[:key]) ] : registry.list(scope: scope)
      json({ organization: organization.slug, settings: rows }, link: links.organization_settings(organization))
    rescue SettingsRegistry::Refused => e
      raise ToolError, e.message
    end
  end
end
