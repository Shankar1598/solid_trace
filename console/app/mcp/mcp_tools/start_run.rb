# frozen_string_literal: true

module McpTools
  # A new Run of a Project, as 'solidtrace start' or 'solidtrace env start'
  # makes it: the Dispatcher's start, called as the user with Console's
  # factory token, so the Run is the user's.
  class StartRun < Base
    description <<~TEXT.squish
      Starts a Run. kind task (the default): an agent of the factory works on prompt with the Project's Factory
      settings. kind environment: a dev environment, the shell of the owner of the token on a new VM of the
      environment machine kind machine_kind, with the Project's repository on a branch from branch, and no agent,
      prompt, report or PR. The owner of the token starts the Run. The answer is the queued Run, with its id, state
      and reason, and the link to its Run page. With interactive true, a task Run starts in a terminal that the owner
      of the token attaches to, with no headless agent first: its first Execution is their take-over, and the agent
      works on the prompt there. When that Execution runs, the Run is taken_over, and get_run gives the Execution's
      form (interactive) and attach, the command that attaches to the terminal. A dev environment is always so: get_run
      gives its attach command first, and ready true when its shell is ready, after a new VM, the clone and the
      setup command. stop_run ends it: the work that is not committed is saved, and the database state is lost. The
      next dev environment of the same owner, Project and branch restores that work, unless fresh is true. When the
      branch has commits that came after the save, the work comes back on top of them with a 3-way merge, and a
      conflict keeps it in the new Run's WIP ref with -kept at its end. The tool refuses a Project that has no
      Factory settings, a task with no prompt or with machine_kind or fresh, a dev environment with a prompt, a
      machine_kind that is not an environment machine kind, a full machine kind, a prompt over 64 KiB, and a branch
      that is not a branch name.
    TEXT
    writes!(open_world: true)
    needs_factory!
    takes_project
    argument :kind, { type: "string", enum: RunKind::ALL, description: "task (the default): an agent works on prompt. " \
                                                                "environment: a dev environment, your shell on a new VM." }
    argument :prompt, { type: "string", description: "The task of a task Run, at most 64 KiB. The agent gets it in its first message. " \
                                                     "A dev environment takes none." }
    argument :machine_kind, { type: "string", description: "Only for a dev environment: its environment machine kind, " \
                                                           "such as dev-us-east1, or its region, such as us-east1, " \
                                                           "when the name of one environment machine kind ends with it." }
    argument :branch, { type: "string", description: "The base branch of the Run: a dev environment's branch starts from it. " \
                                                     "With none, the Project's default base branch, else the repository's default branch." }
    argument :interactive, { type: "boolean", description: "Start a task Run in a terminal that you attach to. Default false." }
    argument :fresh, { type: "boolean", description: "Only for a dev environment: start with a clean checkout, and do not restore " \
                                                     "the work that your last dev environment of the same Project and branch did not commit. Default false." }

    def run
      kind = arguments[:kind].presence || RunKind::TASK
      body = { project: project.slug, prompt: arguments[:prompt].to_s.presence, branch: arguments[:branch].to_s.presence,
               machine_kind: arguments[:machine_kind].to_s.strip.presence }.compact
      # Each only when it is not the default: a Dispatcher older than the
      # field refuses a body with a field that it does not know.
      body[:kind] = kind unless kind == RunKind::TASK
      body[:interactive] = true if arguments[:interactive] == true
      body[:fresh] = true if arguments[:fresh] == true
      run = Dispatcher.new(user: user, organization: organization).request(:post, "/api/v1/runs", body: body)
      json(with_run_kind(run), link: links.run(organization, run["id"]))
    rescue Dispatcher::Refused, Dispatcher::Unavailable => e
      raise ToolError, FactorySettings.message(e)
    end

    private

    # The Dispatcher's Run, with its kind as run_kind, the name that
    # get_run and list_runs give it. A Dispatcher from before the dev
    # environments gives no kind: RunKind.of makes it a task Run.
    def with_run_kind(run)
      run.except("kind").merge("run_kind" => RunKind.of("run_kind" => run["kind"]))
    end
  end
end
