# frozen_string_literal: true

# A run can take a minute. Solid Queue starts the job of the lowest
# priority number first, so the runs come after the quick jobs: the Monitor
# status job and the delivery ticks do not wait behind a queue of runs.
class MonitorEvaluationJob < ApplicationJob
  queue_as :default
  queue_with_priority 10

  def perform(monitor_id)
    monitor = LogMonitor.find_by(id: monitor_id)
    now = Time.current
    return unless monitor&.due?(now)

    MonitorEvaluation.run(monitor, now)
  end
end
