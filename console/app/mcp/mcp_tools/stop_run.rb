# frozen_string_literal: true

module McpTools
  class StopRun < Base
    include RunTool

    description <<~TEXT.squish
      Stops a Run at once: a queued, running, taken-over or waiting Run is stopped, and its live Execution ends.
      The stop cannot be undone, but a message (message_run) continues a stopped task Run in a new Execution. The answer
      is the stopped Run with its Executions, with the link to its Run page. A stop ends a dev environment: the work
      that is not committed is saved, and its VM is deleted. Its data disk, with the checkout, the home and the Docker
      data, stays for the next dev environment of the same Project, branch and machine kind. The tool refuses a Run that is done,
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
