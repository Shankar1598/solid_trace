# frozen_string_literal: true

module McpTools
  class StartRun < Base
    description <<~TEXT.squish
      Starts a Run. Before you start a prompt that runs /solidtrace:autobuild-feature or
      /solidtrace:autobuild-feature-beta, look for acceptance criteria in the task, its ticket and its design doc. When
      there are none, and the person did not choose yet, ask the person to choose. (1) Recommended: write the criteria
      now, in this session, for the person's approval, and put them in the prompt. (2) The Run writes them and waits for
      the approval: the prompt "/solidtrace:autobuild-feature <task>", or
      "/solidtrace:autobuild-feature-beta wait for approval <task>". (3) The Run writes them and continues, and its PR
      lists them as not approved: the prompt "/solidtrace:autobuild-feature-beta unattended <task>". Only the beta can do
      this. kind task (the default): an agent of the factory works on prompt with the
      Project's Factory settings. kind environment: a dev environment, the shell of the owner of the token on a new VM of the
      environment machine kind machine_kind, with the Project's repository on a branch from branch, and no agent,
      prompt, report or PR. The owner of the token starts the Run. The answer is the queued Run, with its id, state
      and reason, and the link to its Run page. With interactive true, a task Run starts in a terminal that the owner
      of the token attaches to, with no headless agent first: its first Execution is their take-over, and the agent
      works on the prompt there. When that Execution runs, the Run is taken_over, and get_run gives the Execution's
      form (interactive) and attach, the command that attaches to the terminal. A dev environment is always so: get_run
      gives its attach command first, and ready true when its shell is ready, after a new VM, the clone and the
      setup command. Its checkout, home and Docker data are on its data disk. stop_run ends it: the work that is not
      committed is saved, the VM is deleted, and the data disk stays free (30 days by default). The next dev environment
      of the same owner, Project, branch and machine_kind gets that disk, with the checkout, the home and the Docker
      data as they were, unless fresh is true. A dev environment on a new data disk (the first one, or a second one at
      the same time) clones the repository and restores the last saved work. When the branch has commits that came
      after the save, the work comes back on top of them with a 3-way merge, and a conflict keeps it in the new Run's
      WIP ref with -kept at its end. With fresh, it starts on a new empty data disk, restores nothing, and the old data
      disk stays until its delete time. The tool refuses a Project that has no
      Factory settings, a task with no prompt or with machine_kind or fresh, a dev environment with a prompt, a
      machine_kind that is not an environment machine kind, a full machine kind, a dev environment of a person who has
      no Personal Bitbucket token (the refusal gives the link of the person's Account page in Console, where only the
      person sets it), a prompt over 64 KiB, a
      branch that is not a branch name, a model with a space or with - at its start, an effort that Claude Code does
      not have, and a dev environment with a model or an effort. model and effort select the model and the effort of
      each Execution of a task Run. Each one has priority over the model or the effort of the repository's
      .solidtrace/factory.toml.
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
    argument :fresh, { type: "boolean", description: "Only for a dev environment: start on a new empty data disk with a clean checkout, " \
                                                     "and restore no saved work. The old data disk stays until its delete time. Default false." }
    argument :model, { type: "string", description: "Only for a task Run: the model of its agent, an alias such as sonnet or a model id. " \
                                                    "With none, the factory file's model applies." }
    argument :effort, { type: "string", description: "Only for a task Run: the effort of its agent, such as high. The tool refuses an " \
                                                     "effort that Claude Code does not have. With none, the factory file's effort applies." }

    def run
      body = { project: project.slug, prompt: arguments[:prompt].to_s.presence, branch: arguments[:branch].to_s.presence,
               machine_kind: arguments[:machine_kind].to_s.strip.presence, model: arguments[:model].to_s.strip.presence,
               effort: arguments[:effort].to_s.strip.presence }.compact
      body[:kind] = arguments[:kind].presence || RunKind::TASK
      body[:interactive] = arguments[:interactive] == true
      body[:fresh] = true if arguments[:fresh] == true
      run = Dispatcher.new(user: user, organization: organization).request(:post, "/api/v1/runs", body: body)
      json(with_run_kind(run), link: links.run(organization, run["id"]))
    rescue Dispatcher::Refused, Dispatcher::Unavailable => e
      raise ToolError, FactorySettings.message(e)
    end

    private

    def with_run_kind(run)
      run.except("kind").merge("run_kind" => run["kind"])
    end
  end
end
