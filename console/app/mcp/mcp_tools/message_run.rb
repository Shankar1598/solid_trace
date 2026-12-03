# frozen_string_literal: true

module McpTools
  # A message to a Run, as 'solidtrace message' sends it: the Dispatcher's
  # message, called as the user with Console's factory token.
  class MessageRun < Base
    description <<~TEXT.squish
      Sends a message to a Run's agent. What the message does depends on the Run's state. A running Run's agent gets
      it at once. A Run that waits on a person, is done, failed or stopped is queued, and a new Execution continues
      its Agent session with the message. A queued Run, a Run that waits on an account limit and a taken-over Run keep
      it until the Run continues. A Closed Run refuses it: start a new Run. The answer is the accepted message (its
      id, and continued true when it queued the Run), with the link to its Run page. A message has no duplicate check:
      after a call that got no answer, read get_run's events before you send it again.
    TEXT
    writes!(open_world: true)
    needs_factory!
    takes_organization
    argument :run, { type: "string", description: "The Run's id. list_runs lists them." }, required: true
    argument :message, { type: "string", description: "The message to the agent, at most 64 KiB." }, required: true

    def run
      id = arguments[:run].to_s
      raise ToolError, "#{id} is not a Run id. list_runs lists them." unless RunTool::RUN_ID.match?(id)

      accepted = Dispatcher.new(user: user, organization: organization)
                           .request(:post, "/api/v1/runs/#{ERB::Util.url_encode(id)}/messages", body: { text: arguments[:message].to_s })
      json(accepted, link: links.run(organization, id))
    rescue Dispatcher::Refused, Dispatcher::Unavailable => e
      raise ToolError, FactorySettings.message(e)
    end
  end
end
