# frozen_string_literal: true

module McpTools
  # The stop of a Run, as 'solidtrace stop' does it: the Dispatcher's stop,
  # called as the user with Console's factory token.
  class StopRun < Base
    description <<~TEXT.squish
      Stops a Run at once: a queued, running, taken-over or waiting Run is stopped, and its live Execution ends.
      The stop cannot be undone, but a message (message_run) continues the stopped Run in a new Execution. The answer
      is the stopped Run with its Executions, with the link to its Run page. The tool refuses a Run that is done,
      failed or stopped, and a Closed Run.
    TEXT
    destructive!(open_world: true)
    needs_factory!
    takes_organization
    argument :run, { type: "string", description: "The Run's id. list_runs lists them." }, required: true

    def run
      id = arguments[:run].to_s
      raise ToolError, "#{id} is not a Run id. list_runs lists them." unless RunTool::RUN_ID.match?(id)

      run = Dispatcher.new(user: user, organization: organization)
                      .request(:post, "/api/v1/runs/#{ERB::Util.url_encode(id)}/stop")
      json(run, link: links.run(organization, id))
    rescue Dispatcher::Refused, Dispatcher::Unavailable => e
      raise ToolError, FactorySettings.message(e)
    end
  end
end
