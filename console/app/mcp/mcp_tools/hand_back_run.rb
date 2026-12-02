# frozen_string_literal: true

module McpTools
  # The hand-back of a taken-over Run, as 'solidtrace hand-back' does it: the
  # Dispatcher's hand-back, called as the user with Console's factory token.
  class HandBackRun < Base
    description <<~TEXT.squish
      Hands a taken-over Run back to the agent. The take-over ends as at a stop: the work that was not committed is
      saved, and the commits are pushed. Then the Run is queued, and a headless Execution continues the same Agent
      session with message, with the saved work restored, to its report and PR. With no message, the agent is told
      to continue the task. Only the person who took the Run over, or an Admin, can hand it back. A second hand-back
      keeps its message for the agent. The answer is the Run, with the link to its Run page. The tool refuses a Run
      that is not taken_over, a take-over that has not started, and a take-over whose wrapper is from before the
      hand-back.
    TEXT
    writes!(open_world: true)
    needs_factory!
    takes_organization
    argument :run, { type: "string", description: "The Run's id. list_runs lists them." }, required: true
    argument :message, { type: "string", description: "A message to the agent, at most 64 KiB." }

    def run
      id = arguments[:run].to_s
      raise ToolError, "#{id} is not a Run id. list_runs lists them." unless RunTool::RUN_ID.match?(id)

      body = { text: arguments[:message].to_s.strip.presence }.compact
      run = Dispatcher.new(user: user, organization: organization)
                      .request(:post, "/api/v1/runs/#{ERB::Util.url_encode(id)}/hand-back", body: body)
      json(run, link: links.run(organization, id))
    rescue Dispatcher::Refused, Dispatcher::Unavailable => e
      raise ToolError, FactorySettings.message(e)
    end
  end
end
