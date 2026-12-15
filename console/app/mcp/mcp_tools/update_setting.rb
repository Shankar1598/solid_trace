# frozen_string_literal: true

module McpTools
  class UpdateSetting < Base
    include SettingsTool

    description "Changes one setting that list_settings lists, with the same checks and the same effects as " \
                "Console's Settings page. Run list_settings first, to see the type, the range and the role of the " \
                "setting. Explain the change to the person before you make it. A setting with needs_confirm " \
                "(agent_sessions.captured_repositories) needs the person's yes to the capture notice: show them " \
                "the notice, and give confirmed: true only when they agree. A change of instance.console_url to " \
                "another host may stop Passkeys: Console refuses it with the counts, and confirmed: true changes " \
                "it anyway. A list is the whole list. null removes a secret, clears a nullable setting, or empties " \
                "a list. #{SettingsTool::SECRET_NOTE} Never print a secret. Answers the setting as list_settings " \
                "does, and notes about the effects. Only the role that the setting names can change it."
    writes!
    takes_organization
    argument :key, { type: "string", description: "The setting's key, such as agent_sessions.artifact_retention_days." },
      required: true
    argument :value, { type: [ "string", "integer", "boolean", "array", "null" ], items: { type: "string" },
      description: "The new value, of the type that list_settings gives. null removes a secret or clears a setting." },
      required: true
    argument :confirmed, { type: "boolean",
      description: "true when the person confirmed the capture notice, or the loss of Passkeys. Never set it without " \
                   "their yes." }

    def run
      key = arguments[:key].to_s
      raise ToolError, "Give value: null removes or clears a setting, so it can not be left out." unless arguments.key?(:value)

      outcome = registry.write(key, arguments[:value], confirmed: arguments[:confirmed] == true)
      refused_write(outcome, key) unless outcome.done?

      json({ organization: organization.slug, key: key, saved: true, setting: registry.get(key), notes: outcome.notes },
        link: settings_link(key))
    rescue SettingsRegistry::Refused => e
      raise ToolError, e.message
    end
  end
end
