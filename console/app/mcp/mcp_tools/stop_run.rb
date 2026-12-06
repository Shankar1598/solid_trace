# frozen_string_literal: true

module McpTools
  # The stop of a Run, as 'solidtrace stop' does it: the Dispatcher's stop,
  # called as the user with Console's factory token.
  class StopRun < Base
    include RunTool

    description <<~TEXT.squish
      Stops a Run at once: a queued, running, taken-over or waiting Run is stopped, and its live Execution ends.
      The stop cannot be undone, but a message (message_run) continues a stopped task Run in a new Execution. The answer
      is the stopped Run with its Executions, with the link to its Run page. A stop ends a dev environment: the work
      that is not committed is saved, and its VM and its database state are deleted. The tool refuses a Run that is done,
      failed or stopped, and a Closed Run.
    TEXT
    destructive!(open_world: true)
    needs_factory!
    takes_organization
    argument :run, { type: "string", description: "The Run's id. list_runs lists them." }, required: true

    def run
      post_to_run("stop")
    end
  end
end
