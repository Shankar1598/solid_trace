# frozen_string_literal: true

class RunDetail
  EXECUTION_STARTED = "execution_started"
  EXECUTION_ENDED = "execution_ended"
  REPORT = "report"
  SNAPSHOT = %w[
    run.id run.seq event.id event.kind run.state run.reason run.trigger run.title run.executions run.model run.effort
    run.pr.url run.pr.outcome run.base_branch run.kind run.machine_kind run.vm execution.id factory.project repository folder
    run.started_by.kind run.started_by.id run.started_by.name actor.kind actor.id actor.name file
  ].freeze

  def initialize(answer)
    @summary = answer.fetch("run")
    @events = Array(answer["events"])
  end

  def to_h
    { run: run, executions: executions, report: report, events: events }
  end

  def run
    fields = @summary.except("seq", "time", "kind")
    fields.merge("base_branch" => latest("run.base_branch"), **RunView.choice(@events),
      "last_event_at" => time(@summary["time"]))
  end

  def executions
    by_id = {}
    @events.each do |event|
      a = attributes(event)
      next unless [ EXECUTION_STARTED, EXECUTION_ENDED ].include?(a["event.kind"]) && a["execution.id"].present?

      execution = by_id[a["execution.id"]] ||= { "id" => a["execution.id"], "started_at" => nil, "ended_at" => nil,
                                                 "form" => "headless", "attach" => nil }
      if a["event.kind"] == EXECUTION_STARTED
        execution["started_at"] = time(event["time"])
        execution["actor"] = actor(a)
      else
        execution["ended_at"] = time(event["time"])
        execution["reason"] = a["execution.reason"]
        execution["exit_code"] = a["execution.exit_code"]&.to_i
      end
      execution["account"] = a["execution.account"] if a["execution.account"]
      execution["vm"] = a["execution.vm"] if a["execution.vm"]
      execution.merge!(RunView.execution_form(a).stringify_keys)
    end
    by_id.values.map { |execution| execution.merge("duration_seconds" => duration(execution)) }
  end

  def report
    event = @events.reverse.find { |e| attributes(e)["event.kind"] == REPORT }
    return unless event

    a = attributes(event)
    {
      "time" => time(event["time"]), "execution_id" => a["execution.id"], "outcome" => a["report.outcome"],
      "summary" => a["report.summary"], "question" => a["report.question"],
      "checks" => list(a["report.checks"]).select { |check| check.is_a?(Hash) }.map { |check| check_h(check) },
      "artifacts" => list(a["report.artifacts"]).map(&:to_s),
    }
  end

  def events
    @events.map do |event|
      a = attributes(event)
      {
        "seq" => a["run.seq"]&.to_i, "time" => time(event["time"]), "kind" => a["event.kind"], "state" => a["run.state"],
        "reason" => a["run.reason"], "execution_id" => a["execution.id"], "actor" => actor(a), "message" => event["message"],
        "details" => a.except(*SNAPSHOT),
      }
    end
  end

  private

  def attributes(event)
    event["attributes"].is_a?(Hash) ? event["attributes"] : {}
  end

  def latest(name)
    @events.reverse_each.map { |event| attributes(event)[name] }.find(&:present?)
  end

  def actor(a)
    { "kind" => a["actor.kind"], "id" => a["actor.id"], "name" => a["actor.name"] }
  end

  def check_h(check)
    status = check["exit_status"]
    { "command" => check["command"], "result" => status.to_s == "0" ? "pass" : "fail", "exit_status" => status,
      "time" => check["time"], "output_tail" => check["output_tail"] }
  end

  def list(value)
    value.is_a?(Array) ? value : []
  end

  def duration(execution)
    return unless execution["started_at"] && execution["ended_at"]

    (Time.iso8601(execution["ended_at"]) - Time.iso8601(execution["started_at"])).round
  end

  def time(value)
    value.present? ? Time.iso8601(value.to_s).utc.iso8601(3) : nil
  rescue ArgumentError
    value
  end
end
