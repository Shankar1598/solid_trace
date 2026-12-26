# frozen_string_literal: true

module McpTools
  class GetProjectSetup < Base
    include ProjectKeyTool

    NO_KEY = "This Project has no key. create_key makes one."

    description "How to send a Project its Events and Logs: the DSN a Sentry SDK takes, the Log ingest URL and key " \
                "that shippers and curl send JSON Logs to as a Bearer token, a curl example, and the Project's keys " \
                "with their ids. The DSN and Log key are the first key's, as the Project and Logs pages show them. " \
                "The Agent Project's key is for Claude Code's OpenTelemetry only, so it has no DSN, Log ingest URL or curl. " \
                "pr_gate is the mode of the factory's PR gate, record or enforce, which update_project sets; null when the " \
                "Project has no Factory settings or the Dispatcher does not give them."
    read_only!
    takes_project

    def run
      keys = project.project_keys.order(:id).to_a
      first = keys.first
      setup = { organization: organization.slug, project: project.slug, dsn: nil, logs: nil, curl: nil,
                keys: keys.map { |key| key_json(key) },
                pr_gate: FactorySettings.new(user: user, project: project, limits: Dispatcher::SHORT).pr_gate }

      if project.agent?
        setup[:note] = [ ProjectKey::AGENT_PROJECT, (NO_KEY unless first) ].compact.join(" ")
      else
        logs_url = project.logs_url(ingest_url)
        setup.merge!(dsn: first&.dsn(ingest_url), logs: { url: logs_url, key: first&.public_key },
                     curl: first && curl(logs_url, first.public_key))
        setup[:note] = NO_KEY unless first
      end

      json(setup, link: links.project(project))
    end

    private

    def curl(logs_url, key)
      [
        "curl -X POST '#{logs_url}' \\",
        "  -H 'Authorization: Bearer #{key}' \\",
        "  -H 'Content-Type: application/json' \\",
        %(  -d '{"message": "Hello from curl", "level": "info", "service": "api"}')
      ].join("\n")
    end
  end
end
