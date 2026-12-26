# frozen_string_literal: true

# The Run of a RunView as get_run gives it.
class RunDetail
  # The Attributes of a run event that are fields of the Run or of the event, and so not in its details.
  SNAPSHOT = %w[
    time level message run.id run.seq event.id event.kind run.state run.reason run.trigger run.title run.executions run.model
    run.effort run.pr.url run.pr.outcome run.base_branch run.kind run.machine_kind run.vm execution.id factory.project
    repository folder run.started_by.kind run.started_by.id run.started_by.name actor.kind actor.id actor.name
  ].freeze
  NOT_OF_GET_RUN = %w[time time_estimated summary question stage tickets tickets_done subagents].freeze

  def initialize(view)
    @view = view
  end

  def to_h
    { run: run, executions: executions, report: report, outcome: outcome, events_missing: @view.events_missing, events: events }
  end

  def run
    @view.run.except(*NOT_OF_GET_RUN).merge("last_event_at" => time(@view.run["time"]),
      "last_event_estimated" => @view.run["time_estimated"] == true)
  end

  def executions
    @view.executions.map do |e|
      e.except(:start, :end, :live, :ready, :logs_project).stringify_keys
        .merge("started_at" => time(e[:start]), "ended_at" => time(e[:end]))
    end
  end

  def report
    report = @view.last_report
    return unless report

    {
      "time" => time(report["at"]), "execution_id" => report["execution_id"], "outcome" => report["outcome"],
      "summary" => report["summary"], "question" => report["question"],
      "checks" => Array(report["checks"]).map { |check| check_h(check) },
      "artifacts" => Array(report["artifacts"]), "artifacts_note" => @view.artifacts_note(report),
    }
  end

  def outcome
    outcome = @view.outcome
    return unless outcome

    revert = outcome["revert"]
    outcome.merge("revert" => revert.merge("at" => time(revert["at"])),
      **%w[recorded_at opened_at decided_at].index_with { |field| time(outcome[field]) })
  end

  def events
    @view.stored_events.map do |event|
      {
        "seq" => event["run.seq"], "time" => time(event["time"]), "kind" => event["event.kind"], "state" => event["run.state"],
        "reason" => event["run.reason"], "execution_id" => event["execution.id"], "actor" => actor(event),
        "message" => event["message"], "details" => event.except(*SNAPSHOT),
      }
    end
  end

  private

  def actor(event)
    { "kind" => event["actor.kind"], "id" => event["actor.id"], "name" => event["actor.name"] }
  end

  def check_h(check)
    { "command" => check["command"], "result" => RunView.passed?(check) ? "pass" : "fail", "exit_status" => check["exit_status"],
      "time" => time(check["started_at"]), "output_tail" => check["output"] }
  end

  def time(value)
    value && Time.iso8601(value).utc.iso8601(3)
  end
end
