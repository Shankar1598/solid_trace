# frozen_string_literal: true

module McpTools
  module SettingsTool
    SECRET_NOTE = "A secret given here passes through your context. The person may prefer to type it in a " \
                  "terminal with `solidtrace settings set KEY`, which reads it from stdin."

    private

    # An API token that no Organization limits reaches the install's
    # settings, and so does an instance admin's own CLI sign-in through
    # Console's settings endpoint. A sign-in of one Organization on the MCP server
    # does not, as for the other instance tools.
    def registry
      @registry ||= SettingsRegistry.new(user: user, organization: organization,
        instance: signed_in_organization.nil? || @instance_reach == true)
    end

    def refused_write(outcome, key)
      lines = outcome.errors.flat_map do |attribute, messages|
        messages.map { |message| error_line(attribute, message, key) }
      end
      raise ToolError, "Not saved: #{lines.join('; ')}."
    end

    def error_line(attribute, message, key)
      case attribute.to_sym
      when :base then message.to_s.chomp(".")
      when :confirmed
        "the capture notice is not confirmed. Show the person this notice: \"#{AgentSessionsSettings::NOTICE}\". " \
          "Call again with confirmed: true only when they say that they did"
      when :passkeys_stop_working then "#{message.to_s.chomp('.')}. Tell the person, and call again with confirmed: true to change it anyway"
      when key.to_sym then "#{key} #{message}"
      else "#{attribute.to_s.humanize} #{message}"
      end
    end

    def settings_link(key)
      return links.organization_settings(organization) if key.start_with?("organization.")
      return links.agent_session_settings(organization) if key.start_with?("agent_sessions.")

      key.match?(/\Ainstance\.(smtp_|mail_from)/) ? links.email_settings(organization) : links.instance_settings(organization)
    end
  end
end
