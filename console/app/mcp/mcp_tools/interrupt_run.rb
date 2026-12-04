# frozen_string_literal: true

module McpTools
  # The interrupt of a running Run, as 'solidtrace interrupt' sends it: the
  # Dispatcher's interrupt, called as the user with Console's factory token.
  class InterruptRun < Base
    include RunTool

    description <<~TEXT.squish
      Interrupts a running Run: the agent's turn and its current tool call stop at once. With a message, the agent
      gets the message, and the Execution continues. With no message, the Execution ends, and the Run waits on a
      person. Only a running Run whose Execution started can be interrupted: message_run continues a Run that waits
      or ended. The answer is the accepted interrupt (the Execution's id, and the message's id when there is one),
      with the link to its Run page. An interrupt has no duplicate check: the Dispatcher accepts a second interrupt
      of a running Execution. After a call that got no answer, read get_run's events before you call it again.
    TEXT
    writes!(open_world: true)
    needs_factory!
    takes_organization
    argument :run, { type: "string", description: "The Run's id. list_runs lists them." }, required: true
    argument :message, { type: "string", description: "A message to the agent after the interrupt, at most 64 KiB." }

    def run
      post_to_run("interrupt", { text: message_text.presence }.compact)
    end
  end
end
