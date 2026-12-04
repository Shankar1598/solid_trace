# frozen_string_literal: true

module McpTools
  # What the Run tools share: the check of the Run id, and the Organization's
  # Agent Project, whose run events hold its Runs. list_runs and get_run read
  # the run events. The tools that change a Run post to the Dispatcher.
  module RunTool
    # A Run id, as the Dispatcher makes it and EventStore reads it.
    RUN_ID = /\A[A-Za-z0-9_-]{1,64}\z/

    private

    def agent_project
      organization.agent_project ||
        raise(ToolError, "Agent sessions are off in #{organization.slug}, so it has no Runs. " \
                         "An Admin turns them on in Settings → Agent sessions.")
    end

    def run_id
      id = arguments[:run].to_s
      raise ToolError, "#{id} is not a Run id. list_runs lists them." unless RUN_ID.match?(id)

      id
    end

    # The message argument with no space at its start or end, as the
    # Dispatcher reads it.
    def message_text
      arguments[:message].to_s.strip
    end

    # The Dispatcher's answer to POST /api/v1/runs/<id>/<verb>, called as the
    # user with Console's factory token, with the link to the Run page. A
    # refusal, or no answer, is a tool error.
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
