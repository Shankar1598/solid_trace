# frozen_string_literal: true

module RunKind
  TASK = "task"
  ENVIRONMENT = "environment"
  ALL = [ TASK, ENVIRONMENT ].freeze

  def self.of(run)
    run["run_kind"].presence || TASK
  end
end
