# frozen_string_literal: true

module McpTools
  # A new Run of a Project, as 'solidtrace start' makes it: the Dispatcher's
  # start, called as the user with Console's factory token, so the Run is the
  # user's.
  class StartRun < Base
    description <<~TEXT.squish
      Starts a Run: an agent of the factory works on prompt with the Project's Factory settings. The owner of the
      token starts the Run. The answer is the queued Run, with its id, state and reason, and the link to its Run
      page. With interactive true, the Run starts in a terminal that the owner of the token attaches to, with no
      headless agent first: its first Execution is their take-over, and the agent works on the prompt there. When
      that Execution runs, the Run is taken_over, and get_run gives the Execution's form (interactive) and attach,
      the command that attaches to the terminal. The tool refuses a Project that has no Factory settings, a prompt
      over 64 KiB, and a branch that is not a branch name.
    TEXT
    writes!(open_world: true)
    needs_factory!
    takes_project
    argument :prompt, { type: "string", description: "The task of the Run, at most 64 KiB. The agent gets it in its first message." },
             required: true
    argument :branch, { type: "string", description: "The base branch of the Run. With none, the Project's default base branch, " \
                                                     "else the repository's default branch." }
    argument :interactive, { type: "boolean", description: "Start the Run in a terminal that you attach to. Default false." }

    def run
      body = { project: project.slug, prompt: arguments[:prompt].to_s, branch: arguments[:branch].to_s.presence }.compact
      # Only when true: a Dispatcher older than interactive refuses a body
      # with a field that it does not know.
      body[:interactive] = true if arguments[:interactive] == true
      run = Dispatcher.new(user: user, organization: organization).request(:post, "/api/v1/runs", body: body)
      json(run, link: links.run(organization, run["id"]))
    rescue Dispatcher::Refused, Dispatcher::Unavailable => e
      raise ToolError, FactorySettings.message(e)
    end
  end
end
