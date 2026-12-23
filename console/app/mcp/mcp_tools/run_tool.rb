# frozen_string_literal: true

module McpTools
  module RunTool
    RUN_ID = /\A[A-Za-z0-9_-]{1,64}\z/

    private

    def agent_project
      organization.agent_project ||
        raise(ToolError, "Agent sessions are off in #{organization.slug}, so it has no Runs. " \
                         "An Admin turns them on in Settings → Agent sessions.")
    end

    # Runs need Agent sessions, also for a tool that reads only the Dispatcher.
    def require_agent_project!
      agent_project
    end

    def read_dispatcher(needs:, not_found: nil, &block)
      read = DispatcherRead.of(user: user, organization: organization, needs: needs, reader: "This tool", &block)
      answered(read, not_found: not_found).answer
    end

    def answered(read, not_found: nil)
      return read if read.ok?

      raise ToolError, read.state == "not_found" && not_found ? not_found : "#{read.title}: #{read.message}"
    end

    def run_id
      id = arguments[:run].to_s
      raise ToolError, "#{id} is not a Run id. list_runs lists them." unless RUN_ID.match?(id)

      id
    end

    def message_text
      arguments[:message].to_s.strip
    end

    def post_to_run(verb, body = nil)
      id = run_id
      answer = Dispatcher.new(user: user, organization: organization)
                         .request(:post, "/api/v1/runs/#{id}/#{verb}", body: body)
      json(answer, link: links.run(organization, id))
    rescue Dispatcher::Refused, Dispatcher::Unavailable => e
      raise ToolError, FactorySettings.message(e)
    end
  end
end
