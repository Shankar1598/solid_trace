# frozen_string_literal: true

module McpTools
  class GetCaptureSnippets < Base
    KINDS = %w[telemetry managed_settings].freeze

    description "Gives the JSON of the Claude Code settings for SolidTrace. No page of Console shows it. " \
                "telemetry is the block for ~/.claude/settings.json that sends Claude Code's OpenTelemetry events " \
                "to the Agent Project: it needs Agent sessions on. managed_settings is the block for Claude Code's " \
                "managed settings that pushes the SolidTrace plugin to every machine; with_telemetry adds the " \
                "telemetry to it. The telemetry blocks hold the public key of the Agent Project, or <key> when it " \
                "has none."
    read_only!
    takes_organization
    argument :kind, { type: "string", enum: KINDS, description: "Which block." }, required: true
    argument :with_telemetry, { type: "boolean", description: "For managed_settings: add the telemetry." }

    def run
      kind = arguments[:kind].to_s
      raise ToolError, "kind must be one of #{KINDS.join(', ')}." unless kind.in?(KINDS)

      props = CaptureSetup.props(organization: organization, version: Rails.application.config.x.solidtrace_version,
        console_url: console_url, ingest_url: PublicUrls.cli_ingest_url(request_url))
      telemetry = props[:telemetry]
      with_telemetry = kind == "telemetry" || arguments[:with_telemetry] == true
      if with_telemetry && telemetry.nil?
        raise ToolError, "Agent sessions are off, so there is no Agent Project to send telemetry to. " \
                         "update_setting agent_sessions.captured_repositories turns them on."
      end

      snippet = if kind == "telemetry"
        telemetry[:user_settings]
      else
        with_telemetry ? telemetry[:managed_settings] : props[:managed_settings]
      end
      notes = []
      notes << "The Agent Project has no key yet, so the block shows <key>. An admin makes the key on the page of the Agent Project." if with_telemetry && !telemetry[:has_key]
      notes << props[:version_note] if props[:version_note]
      json({ organization: organization.slug, kind: kind, snippet: snippet, notes: notes }, link: links.get_started(organization))
    end
  end
end
