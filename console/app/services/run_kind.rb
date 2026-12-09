# frozen_string_literal: true

# The kinds of a Run, as the run events (run.kind) and the Dispatcher name
# them: a task Run, which an agent works on, or a dev environment, a
# person's shell on a new VM.
module RunKind
  TASK = "task"
  ENVIRONMENT = "environment"
  ALL = [ TASK, ENVIRONMENT ].freeze

  # The kind of a Run as EventStore gives it (run_kind). An EventStore from
  # before the dev environments gives none: each of its Runs is a task Run.
  def self.of(run)
    run["run_kind"].presence || TASK
  end
end
