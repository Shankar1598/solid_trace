# frozen_string_literal: true

module McpTools
  # The interrupt of a running Run, as 'solidtrace interrupt' sends it: the
  # Dispatcher's interrupt, called as the user with Console's factory token.
  class InterruptRun < Base
    description <<~TEXT.squish
      Interrupts a running Run: the agent's turn and its current tool call stop at once. With a message, the agent
      gets the message, and the Execution continues. With no message, the Execution ends, and the Run waits on a
      person. Only a running Run whose Execution started can be interrupted: message_run continues a Run that waits
      or ended. The answer is the accepted interrupt (the Execution's id, and the message's id when there is one),
      with the link to its Run page.
    TEXT
    writes!(open_world: true)
    needs_factory!
    takes_organization
    argument :run, { type: "string", description: "The Run's id. list_runs lists them." }, required: true
    argument :message, { type: "string", description: "A message to the agent after the interrupt, at most 64 KiB." }

    def run
      id = arguments[:run].to_s
      raise ToolError, "#{id} is not a Run id. list_runs lists them." unless RunTool::RUN_ID.match?(id)

      body = { text: arguments[:message].to_s.strip.presence }.compact
      accepted = Dispatcher.new(user: user, organization: organization)
                           .request(:post, "/api/v1/runs/#{ERB::Util.url_encode(id)}/interrupt", body: body)
      json(accepted, link: links.run(organization, id))
    rescue Dispatcher::Refused, Dispatcher::Unavailable => e
      raise ToolError, FactorySettings.message(e)
    end
  end
end
