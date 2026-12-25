# frozen_string_literal: true

module McpTools
  class UpdateProject < Base
    description "Changes a Project's description, which says what it holds so agents can tell which Project to query, " \
                "or how many days back its Logs and its traces' Spans are kept, or, for the Agent Project, how many days its Artifacts are kept, " \
                "or the mode of its factory's PR gate. Arguments left out stay as they are. Only an Organization admin can."
    writes!
    takes_project
    argument :description, {
      type: "string",
      description: "What the Project holds, such as the checkout service's errors and Logs. An empty string clears it.",
    }
    argument :log_retention_days, { type: "integer", description: "How many days back its Logs are kept." }
    argument :trace_retention_days, { type: "integer", description: "How many days back its traces' Spans are kept." }
    argument :artifact_retention_days, {
      type: "integer",
      description: "The Agent Project only: how many days each Artifact (a screenshot or a video that proves a PR) is kept, " \
                   "from 1 to #{Project::ARTIFACT_RETENTION_MAX_DAYS}. Older files are deleted once a day, also the files already uploaded.",
    }
    argument :pr_gate, {
      type: "string",
      enum: %w[record enforce],
      description: "The PR gate of a Project with Factory settings, which looks at what each `solidtrace pr` call of a Run misses: " \
                   "a Review record at the pushed commit with a review run and no undecided finding, a clean check that passed " \
                   "at that commit, and no open Build ticket. record, the default, only records it on the Run. enforce also " \
                   "opens no PR for a Run while something is missing; an agent VM image that is too old to send these facts " \
                   "cannot pass it.",
    }

    def run
      authorize!(project, :update?, "change a Project's settings")
      project.assign_attributes(arguments.slice(:description, :log_retention_days, :trace_retention_days, :artifact_retention_days))
      # Console's values are checked first and saved last, so that a wrong value or a Dispatcher error changes nothing.
      raise ActiveRecord::RecordInvalid, project unless project.valid?

      mode = arguments[:pr_gate]
      save_pr_gate(mode) if mode
      project.save!

      json({ organization: organization.slug, project: ProjectOptionSerializer.new(project).as_json, pr_gate: mode }.compact,
        link: links.project(project))
    end

    private

    def save_pr_gate(mode)
      FactorySettings.new(user: user, project: project).save_pr_gate(mode)
    rescue FactorySettings::NoSettings, Dispatcher::Unavailable => e
      raise ToolError, e.message
    rescue Dispatcher::Refused => e
      raise ToolError, FactorySettings.message(e)
    end
  end
end
