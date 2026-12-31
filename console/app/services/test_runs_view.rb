# frozen_string_literal: true

# The test runs of a Project, read from its Logs with Queries. There is no table of runs.
class TestRunsView
  include EventStoreView

  LISTED_FOR = 14.days
  # The longest run that the page of a run reads, from its start.
  LONGEST_RUN = 24.hours
  TIMEOUT_SECONDS = 10
  # The longest that one page or tool reads, with all its Queries.
  LONGEST_READ = 30.seconds

  EVENTS = %(event in ("batch_started", "test_result", "batch_error", "batch_ended"))
  LINE_FIELDS = %w[event status spec title planned not_run refs].freeze
  CASE_FIELDS = %w[case_id duration_seconds attempts error screenshot video].freeze

  TooLarge = Class.new(EventStore::Unavailable)

  attr_reader :project

  def initialize(project:, now: Time.current)
    @project = project
    @now = now
  end

  # The runs that started in the last 14 days, newest first. A run that is too large for one Query is
  # left out, so that it does not hide the others.
  def runs
    event_store_answer("test runs") do
      # One day more, so that a run that started before the 14 days is known as such and left out.
      from = @now - LISTED_FOR - 1.day
      lines = read("isnotempty(run_id) and #{EVENTS}", summarize_lines([ "run_id", "batch", *LINE_FIELDS ]), from: from, leave_out_large: true)
      build(lines, from: from, leave_out_large: true).select { |run| run.started_at >= @now - LISTED_FOR }.sort_by(&:started_at).reverse
    end || []
  end

  # One run, or nil when the Project has no test run with this id. at is its start, when the caller
  # knows it: without it, one Query over the Project's Log retention finds it.
  def run(run_id, at: nil)
    event_store_answer("test run") do
      condition = "run_id == #{literal(run_id)}"
      at ||= started_at(condition)
      next unless at

      from = at - 1.hour
      to = [ at + LONGEST_RUN, @now + 1.hour ].min
      lines = read("#{condition} and #{EVENTS}", summarize_lines([ "run_id", "batch", *LINE_FIELDS, *CASE_FIELDS ]),
        from: from, to: to)
      build(lines, from: from, to: to).first
    end
  end

  def to_h(runs)
    { project: project_ref(project), event_store: event_store, runs: runs.map(&:summary) }
  end

  private

  # What EventStoreView asks for to say whether EventStore answered.
  def answer
    @answer
  end

  def build(lines, from:, to: @now + 1.hour, leave_out_large: false)
    lines = lines.group_by { |row| row["run_id"].to_s }
    return [] if lines.empty?

    activity = read(among(lines.keys), "summarize first = min(time), last = max(time) by run_id, batch", from: from, to: to,
      leave_out_large: leave_out_large)
      .group_by { |row| row["run_id"].to_s }
    lines.map { |id, rows| TestRun.new(id: id, lines: rows, activity: activity.fetch(id, []), now: @now) }
  end

  def summarize_lines(fields)
    "summarize last = max(time) by #{fields.join(', ')}"
  end

  def started_at(condition)
    days = project.log_retention_days || InstanceSetting.current.default_log_retention_days
    first = read("#{condition} and #{EVENTS}", "summarize first = min(time)", from: @now - days.days).dig(0, "first")
    first && Time.iso8601(first)
  end

  def among(ids)
    "run_id in (#{ids.map { |id| literal(id) }.join(', ')})"
  end

  # The rows of a table as hashes. A table that EventStore cut is read again with half of its runs at a time.
  def read(condition, stages, from:, to: @now + 1.hour, leave_out_large: false)
    table = table_of("where #{condition} | #{stages}", from: from, to: to)
    return rows_of(table) unless table["truncated"]

    ids = rows_of(table_of("where #{condition} | summarize count() by run_id", from: from, to: to)).map { |row| row["run_id"].to_s }
    if ids.size < 2
      return [] if leave_out_large

      raise TooLarge, "The test run has more lines than one Query returns."
    end

    ids.each_slice((ids.size / 2.0).ceil).flat_map do |half|
      read("(#{condition}) and #{among(half)}", stages, from: from, to: to, leave_out_large: leave_out_large)
    end
  end

  def table_of(query, from:, to:)
    now = Process.clock_gettime(Process::CLOCK_MONOTONIC)
    @read_until ||= now + LONGEST_READ
    raise EventStore::Unavailable, "The test runs took more than #{LONGEST_READ.to_i} seconds to read." if now > @read_until

    EventStore.query_logs(project_id: project.id, query: query, from: from, to: to, timeout_seconds: TIMEOUT_SECONDS).fetch("table")
  end

  def rows_of(table)
    names = table.fetch("columns").map { |column| column.fetch("name") }
    table.fetch("rows").map { |row| names.zip(row).to_h }
  end

  def literal(text)
    escaped = text.to_s.gsub(/[\\"]/) { |character| "\\#{character}" }.gsub("\n") { "\\n" }.gsub("\r") { "\\r" }.gsub("\t") { "\\t" }
    %("#{escaped}")
  end
end
