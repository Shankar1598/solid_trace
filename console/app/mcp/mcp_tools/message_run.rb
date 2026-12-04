# frozen_string_literal: true

module McpTools
  class MessageRun < Base
    include RunTool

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
      post_to_run("messages", { text: message_text })
    end
  end
end
