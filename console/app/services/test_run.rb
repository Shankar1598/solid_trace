# frozen_string_literal: true

# One test run, read from its Logs: the state of each Part, its cases and the state of the run.
#
# lines are rows of the run's test event Logs (batch_started, test_result, batch_error and
# batch_ended), each with "last", the time of its newest Log. activity has one row for each part
# with "first" and "last", the times of its oldest and newest Log of any kind.
class TestRun
  SILENT_AFTER = 60.minutes
  CASE_STATUSES = %w[failed flaky].freeze
  # A higher part number is an id or a date, so it does not say that parts are missing below it.
  HIGHEST_PART = 999
  # The end statuses of a part whose tests did not run to their end.
  END_PROBLEMS = {
    "not_started" => "The tests did not start",
    "stopped" => "The tests stopped before their end",
    "timedout" => "The tests reached their time limit",
    "interrupted" => "The tests were interrupted",
    "no_cases" => "There were no cases to run",
  }.freeze

  Part = Struct.new(:batch, :state, :end_status, :planned, :done, :passed, :failed, :flaky, :skipped, :suites, :problems, keyword_init: true) do
    def working?
      state == "running"
    end
  end

  attr_reader :id, :started_at, :last_log_at, :refs, :parts, :cases, :errors

  def initialize(id:, lines:, activity:, now: Time.current)
    @id = id
    @now = now
    lines_of = lines.group_by { |row| row["batch"].to_s }
    seen = activity.to_h { |row| [ row["batch"].to_s, [ time(row["first"]), time(row["last"]) ] ] }
    times = seen.values.flatten + lines.map { |row| time(row["last"]) }
    @started_at = times.min
    @last_log_at = times.max
    @refs = newest(lines.select { |row| row["refs"].present? })&.fetch("refs").to_s
    @cases = []
    @errors = []
    # A Log of the run with no batch is not of a part, when the parts have a batch.
    seen.delete("") if lines_of.keys.any?(&:present?)
    batches = lines_of.keys | seen.keys
    @parts = (batches | missing(batches)).sort_by { |batch| [ batch.to_i, batch ] }.map do |batch|
      part(batch, lines_of.fetch(batch, []), seen.dig(batch, 1))
    end
    judge_missing_parts
  end

  # Not complete wins over Failed: a run that did not test all is never shown as only Failed.
  def state
    return "not_complete" if parts.any? { |part| part.problems.any? }
    return "running" if parts.any? { |part| part.state != "ended" }

    failed.positive? ? "failed" : "passed"
  end

  # True while a part can still send a line, so that a page reads the run again.
  def active?
    parts.any?(&:working?)
  end

  def planned
    parts.sum { |part| part.planned.to_i }
  end

  def done
    parts.sum(&:done)
  end

  def passed
    parts.sum(&:passed)
  end

  def failed
    parts.sum(&:failed)
  end

  def flaky
    parts.sum(&:flaky)
  end

  def skipped
    parts.sum(&:skipped)
  end

  def suites_done
    parts.sum { |part| part.suites.count { |suite| !suite[:working] } }
  end

  def parts_ended
    parts.count { |part| part.state == "ended" }
  end

  def summary
    {
      id: id, state: state, active: active?, refs: refs, started_at: iso(started_at), planned: planned, done: done,
      passed: passed, failed: failed, flaky: flaky, skipped: skipped, suites_done: suites_done,
      parts_ended: parts_ended, parts: parts.size,
    }
  end

  def to_h
    summary.merge(
      last_log_at: iso(last_log_at), parts: parts.map(&:to_h),
      failed_cases: cases_with("failed"), flaky_cases: cases_with("flaky"), errors: errors
    )
  end

  private

  def part(batch, lines, seen_at)
    by_event = lines.group_by { |row| row["event"] }
    started = newest(by_event["batch_started"])
    ended = newest(by_event["batch_ended"])
    # A part that starts again after its end is at work again.
    ended = nil if ended && started && time(started["last"]) > time(ended["last"])
    cases = by_event.fetch("test_result", []).group_by { |row| [ row["spec"], row["title"] ] }.values.map { |rows| newest(rows) }
    errors = by_event.fetch("batch_error", [])
    @cases.concat(cases.select { |row| CASE_STATUSES.include?(row["status"]) }.map { |row| case_of(row, batch) })
    @errors.concat(errors.map { |row| { batch: batch, error: row["error"].to_s } })

    state = state_of(lines, ended, seen_at)
    part = Part.new(
      batch: batch, state: state, end_status: ended&.fetch("status"),
      planned: whole(started&.fetch("planned")) || whole(ended&.fetch("planned")), done: cases.size, **counts(cases),
      suites: suites_of(cases, working: state == "running")
    )
    part.problems = problems(part, started: started, ended: ended, errors: errors)
    part
  end

  def counts(cases)
    statuses = cases.map { |row| row["status"] }.tally
    %w[passed failed flaky skipped].to_h { |status| [ status.to_sym, statuses.fetch(status, 0) ] }
  end

  # The suites in the order of their first result. The Logs do not say how many cases a suite has,
  # so the suite of the newest result counts as at work until its part ends.
  def suites_of(cases, working:)
    newest_spec = newest(cases)&.fetch("spec") if working
    suites = cases.group_by { |row| row["spec"] }.sort_by { |_, rows| rows.map { |row| time(row["last"]) }.min }
    suites.map { |spec, rows| { spec: spec.to_s, done: rows.size, **counts(rows).slice(:failed, :flaky), working: working && spec == newest_spec } }
  end

  def state_of(lines, ended, seen_at)
    return "ended" if ended
    return "not_seen" if lines.empty? && seen_at.nil?

    last = [ seen_at, *lines.map { |row| time(row["last"]) } ].compact.max
    @now - last >= SILENT_AFTER ? "silent" : "running"
  end

  def problems(part, started:, ended:, errors:)
    problems = []
    problems << "An error outside a case" if errors.any?
    problems << "No Log for #{SILENT_AFTER.in_minutes.to_i} minutes" if part.state == "silent"
    return problems unless ended

    status = ended["status"]
    if END_PROBLEMS.key?(status)
      problems << END_PROBLEMS[status]
    elsif status == "failed" && part.failed.zero?
      problems << "The tests ended as failed, with no failed case"
    elsif status != "failed" && status != "passed"
      problems << "The tests ended with status #{status}"
    elsif !started
      problems << "No start line came"
    end
    without_result = [ part.planned.to_i - part.done, whole(ended["not_run"]).to_i ].max
    if without_result.positive?
      problems << "#{without_result} #{'case'.pluralize(without_result)} with no result"
    elsif part.done.zero? && status != "no_cases" && status != "not_started"
      problems << "No case has a result"
    end
    problems
  end

  # The data does not say how many parts a run has. A number that is missing below the highest
  # one is a part that did not come.
  def missing(batches)
    numbers = batches.filter_map { |batch| Integer(batch, 10, exception: false) }
    return [] if numbers.empty? || numbers.size != batches.size || numbers.max > HIGHEST_PART

    ((0..numbers.max).to_a - numbers).map(&:to_s)
  end

  # A part that did not come yet can still come while another part works.
  def judge_missing_parts
    return if parts.any?(&:working?)

    parts.select { |part| part.state == "not_seen" }.each { |part| part.problems << "This part did not come" }
  end

  def case_of(row, batch)
    {
      batch: batch, status: row["status"], case_id: row["case_id"].to_s, title: row["title"].to_s, spec: row["spec"].to_s,
      duration_seconds: whole(row["duration_seconds"]), attempts: whole(row["attempts"]), error: row["error"].to_s,
      screenshot: web_link(row["screenshot"]), video: web_link(row["video"]),
    }
  end

  def cases_with(status)
    cases.select { |found| found[:status] == status }.sort_by { |found| [ found[:batch].to_i, found[:spec], found[:title] ] }
  end

  # The links come from Logs, so only a web address is one to open.
  def web_link(link)
    link if link.to_s.match?(%r{\Ahttps?://}i)
  end

  # A count from a Log, which can hold any type.
  def whole(value)
    Integer(value, exception: false)
  end

  def newest(rows)
    rows&.max_by { |row| time(row["last"]) }
  end

  def time(text)
    Time.iso8601(text)
  end

  def iso(time)
    time.utc.iso8601(3)
  end
end
