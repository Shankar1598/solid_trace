# frozen_string_literal: true

class MonitorEvaluation
  MATCHED_LOGS = 10
  TIMEOUTS_BEFORE_SKIPPING = 3
  MAX_LOG_MESSAGE = 1000
  RUN_LEASE = 5.minutes
  STATES_PER_WRITE = 1_000
  MAX_GROUPS = 10_000
  TABLE_CUT_TEMPLATE = "The %s gives more than #{MAX_GROUPS.to_fs(:delimited)} rows, the most %s, so a " \
    "run can't compare every group with the threshold: group by fewer columns, or filter the %s."
  TABLE_CUT = format(TABLE_CUT_TEMPLATE, "Query", "EventStore answers", "Logs before the summarize").freeze
  SQL_TABLE_CUT = format(TABLE_CUT_TEMPLATE, "SQL", "a run compares", "rows before the GROUP BY").freeze
  SQL_OFF = "#{LogMonitor::SQL_QUERIES_OFF}, so the Monitor's SQL can't run. An instance admin can turn them on again.".freeze
  CHANGED_DURING_RUN = "The Monitor was changed during this run, so the run changed nothing. The next run checks it again."

  OUT_OF_TIME = "The Query over the current range took the run's #{LogMonitor::RUN_TIMEOUT_SECONDS} s, leaving none " \
    "to read the Baseline's: filter the Logs before the summarize, or shorten the range."

  class Unusable < StandardError; end

  Reading = Data.define(:value, :baseline)
  NO_DATA = Reading.new(nil, nil)

  Found = Data.define(:column, :from, :to, :baseline_range, :groups)

  def self.preview(monitor, now)
    new(monitor, now, hold_if_incomplete: false).preview
  end

  def preview
    found = read_threshold
    found.with(groups: found.groups.map do |key, reading|
      firing = @monitor.threshold.nil? ? reading.value.nil? : fires?(reading)
      { group: key.empty? ? {} : JSON.parse(key), value: reading.value, baseline: reading.baseline, firing: firing }
    end)
  end

  def self.run(monitor, now)
    started = take(monitor)
    return unless started

    begin
      new(monitor, now).run
    ensure
      LogMonitor.where(id: monitor.id, run_started_at: started).update_all(run_started_at: nil)
    end
  end

  def self.take(monitor)
    started = Time.current
    free = LogMonitor.where(run_started_at: nil).or(LogMonitor.where(run_started_at: ...(started - RUN_LEASE)))
    started if free.where(id: monitor.id).update_all(run_started_at: started) == 1
  end
  private_class_method :take

  def initialize(monitor, now, hold_if_incomplete: true)
    @monitor = monitor
    @now = now
    @hold_if_incomplete = hold_if_incomplete
    @version = monitor.updated_at
    @started = Process.clock_gettime(Process::CLOCK_MONOTONIC)
  end

  def run
    @monitor.kind_threshold? ? run_threshold : run_match
  rescue EventStore::Rejected => e
    failed(EventStore.error_text(e.body))
  rescue EventStore::Unavailable => e
    failed(e.message)
  end

  private

  def run_threshold
    found = read_threshold
    record do
      firing = move_states(found.groups, column: found.column, from: found.from, to: found.to,
        baseline_range: found.baseline_range)
      finish(firing: firing)
    end
  rescue EventStore::Incomplete => e
    held(e)
  rescue EventStore::TimedOut => e
    failed(EventStore.error_text(e.body))
  rescue Unusable => e
    failed(e.message)
  end

  def read_threshold
    if @monitor.compares_the_change? && (problem = @monitor.baseline_past_retention)
      raise Unusable, "The Baseline #{problem}."
    end

    from, to = @monitor.window(@now)
    column, rows = rows_of(table_over(from, to, LogMonitor::RUN_TIMEOUT_SECONDS))
    readings = rows.transform_values { |value| Reading.new(value, nil) }
    if @monitor.compares_the_change?
      baseline_range = @monitor.baseline_window(@now)
      _, before = rows_of(table_over(*baseline_range, time_left))
      readings = rows.to_h { |key, value| [ key, Reading.new(value, before.fetch(key, 0)) ] }
    end
    groups = @monitor.notify_by_group ? readings : the_worst(readings)
    groups = { "" => NO_DATA } if groups.empty? && @monitor.alert_on_no_data
    Found.new(column: column, from: from, to: to, baseline_range: baseline_range, groups: groups)
  end

  def fires?(reading)
    reading.value.nil? || @monitor.breached?(reading.value, reading.baseline)
  end

  def table_over(from, to, timeout)
    return sql_table_over(from, to, timeout) if @monitor.language_sql?

    answer = EventStore.query_logs(
      project_id: @monitor.project_id, query: @monitor.query, from: from, to: to, timeout_seconds: timeout,
      hold_if_incomplete: @hold_if_incomplete
    )
    table = answer["table"]
    raise Unusable, "The Query returns Logs, not a table: end it in a summarize of one number." unless table
    raise Unusable, TABLE_CUT if table["truncated"]

    table
  end

  def sql_table_over(from, to, timeout)
    answer = EventStore.run_logs_sql(
      project_id: @monitor.project_id, sql: @monitor.query, from: from, to: to,
      timeout_seconds: [ timeout, LogMonitor::SQL_READ_TIMEOUT_SECONDS ].min, hold_if_incomplete: @hold_if_incomplete
    )
    table = answer["table"] || {}
    raise Unusable, SQL_TABLE_CUT if table["truncated"] || Array(table["rows"]).size > MAX_GROUPS

    table
  rescue EventStore::SQLQueriesOff
    raise Unusable, SQL_OFF
  end

  def time_left
    left = (LogMonitor::RUN_TIMEOUT_SECONDS - (Process.clock_gettime(Process::CLOCK_MONOTONIC) - @started)).floor(3)
    raise Unusable, OUT_OF_TIME if left <= 0

    left
  end

  def rows_of(table)
    columns = table["columns"] || []
    numbers = columns.each_index.select { |i| columns[i]["type"] == "number" }
    unless numbers.size == 1
      raise Unusable, "The #{@monitor.text_name} gives #{numbers.size} numbers per group, not one to compare with the threshold."
    end

    at = numbers.first
    rows = {}
    (table["rows"] || []).each do |row|
      value = row[at]
      next unless value.is_a?(Numeric)

      key = group_key(columns, row, at)
      rows[key] = rows.key?(key) ? @monitor.worse(rows[key], value) : value
    end
    [ columns[at]["name"], rows ]
  end

  def the_worst(readings)
    return {} if readings.empty?

    big = readings.values.reject { |reading| @monitor.below_minimum?(reading.value, reading.baseline) }
    candidates = (big.presence || readings.values).map { |reading| [ reading, compared(reading) ] }
    worst = candidates.map(&:last).reduce { |a, b| @monitor.worse(a, b) }
    { "" => candidates.find { |_, number| number == worst }.first }
  end

  def compared(reading)
    @monitor.compares_the_change? ? LogMonitor.change(reading.value, reading.baseline) : reading.value
  end

  def group_key(columns, row, at)
    group = columns.each_with_index.filter_map { |column, i| [ column["name"], row[i] ] unless i == at }.to_h
    group.empty? ? "" : group.to_json
  end

  def move_states(groups, column:, from:, to:, baseline_range: nil)
    states = @monitor.states.index_by(&:group_key)
    facts = { "column" => column, "threshold" => @monitor.threshold, "operator" => @monitor.operator,
              "from" => from.utc.iso8601, "to" => to.utc.iso8601 }
    if baseline_range
      facts.merge!("compare" => "change", "baseline_setting" => @monitor.baseline,
        "baseline_from" => baseline_range.first.utc.iso8601, "baseline_to" => baseline_range.last.utc.iso8601)
    end
    changed = []
    firing_count = 0

    groups.each do |key, reading|
      value, baseline = reading.value, reading.baseline
      state = states.delete(key)
      status, since = state ? [ state.status, state.since ] : [ "ok", @now ]
      firing = fires?(reading)
      firing_count += 1 if firing
      if firing != (status == "firing")
        kind = firing ? IntegrationNotification::MONITOR_FIRING : IntegrationNotification::MONITOR_RESOLVED
        no_data = firing ? value.nil? : state.last_value.nil?
        notify(kind, key, facts.merge("value" => value, "no_data" => no_data).merge(change_facts(reading)))
        status, since = (firing ? "firing" : "ok"), @now
      end
      next if state && state.status == status && state.last_value == value && state.last_baseline == baseline

      changed << { group_key: key, status: status, since: since, last_value: value, last_baseline: baseline }
    end

    gone = []
    states.each_value do |state|
      next gone << state.id if state.status_ok?

      notify(IntegrationNotification::MONITOR_RESOLVED, state.group_key,
        facts.merge("value" => nil, "absent" => true, "no_data" => state.last_value.nil?).merge(change_facts(NO_DATA)))
      changed << { group_key: state.group_key, status: "ok", since: @now, last_value: nil, last_baseline: nil }
    end

    @monitor.states.where(id: gone).delete_all if gone.any?
    changed.each_slice(STATES_PER_WRITE) do |rows|
      @monitor.states.upsert_all(rows, unique_by: %i[monitor_id group_key])
    end
    firing_count
  end

  def change_facts(reading)
    return {} unless @monitor.compares_the_change?

    { "baseline" => reading.baseline, "change" => LogMonitor.change_fact(reading.value, reading.baseline) }
  end

  def run_match
    return start_again if @monitor.ingest_cursor.nil?
    return start_again(skipping: true) if @monitor.timeouts_in_a_row >= TIMEOUTS_BEFORE_SKIPPING

    answer = EventStore.logs_ingested_after(
      project_id: @monitor.project_id, query: @monitor.query, after_batch: @monitor.ingest_cursor,
      limit: MATCHED_LOGS, timeout_seconds: LogMonitor::RUN_TIMEOUT_SECONDS
    )
    logs = Array(answer["logs"]).first(MATCHED_LOGS)
    total = [ answer["total"].to_i, logs.size ].max

    record do
      notify_matched(logs, total) if total.positive?
      @monitor.update_columns(ingest_cursor: answer.fetch("ingest_cursor"), ingest_cursor_at: @now, timeouts_in_a_row: 0)
      finish(matched: total)
    end
  rescue EventStore::TimedOut => e
    timed_out(EventStore.error_text(e.body))
  end

  def notify_matched(logs, total)
    payload = {
      "logs" => logs.map { |log| slim(log) },
      "total" => total,
      "from" => matched_from(logs),
      "to" => @now.utc.iso8601,
      "logs_skipped_at" => @monitor.logs_skipped_at&.utc&.iso8601,
    }
    notify(IntegrationNotification::MONITOR_MATCHED, "", payload)
    @monitor.update_columns(logs_skipped_at: nil)
  end

  def matched_from(logs)
    times = logs.filter_map { |log| Time.iso8601(log["time"].to_s) rescue nil }
    times << @monitor.ingest_cursor_at - LogMonitor::PROCESSING_LAG if @monitor.ingest_cursor_at
    times.min&.utc&.iso8601
  end

  def slim(log)
    log.slice("id", "time", "level", "service").merge("message" => log["message"].to_s.truncate(MAX_LOG_MESSAGE))
  end

  def timed_out(error)
    @monitor.timeouts_in_a_row += 1
    if @monitor.timeouts_in_a_row < TIMEOUTS_BEFORE_SKIPPING
      @monitor.update_columns(timeouts_in_a_row: @monitor.timeouts_in_a_row)
      return failed(error)
    end

    start_again(skipping: true, error: error)
  end

  def start_again(skipping: false, error: nil)
    answer = EventStore.logs_ingested_after(
      project_id: @monitor.project_id, query: @monitor.query, after_batch: "",
      timeout_seconds: LogMonitor::RUN_TIMEOUT_SECONDS
    )
    record do
      @monitor.arm(answer.fetch("ingest_cursor"), @now)
      @monitor.logs_skipped_at = @now if skipping
      @monitor.update_columns(@monitor.slice(:ingest_cursor, :ingest_cursor_at, :timeouts_in_a_row, :logs_skipped_at))
      note = "#{error} Runs timed out #{TIMEOUTS_BEFORE_SKIPPING} times in a row, so the Monitor started again " \
        "from the newest Logs and skipped those ingested since its last run." if error
      finish(matched: 0, logs_skipped: skipping, error: note)
    end
  rescue EventStore::Unavailable, EventStore::Rejected => e
    @monitor.update_columns(timeouts_in_a_row: @monitor.timeouts_in_a_row) if @monitor.timeouts_in_a_row_changed?
    why = e.body ? EventStore.error_text(e.body) : e.message
    failed(error ? "#{error} Starting again from the newest Logs failed: #{why}" : why)
  end

  def notify(kind, group_key, payload)
    @changes << [ kind, group_key, payload ]
  end

  def failed(error)
    record { finish(error: error) }
  end

  def held(incomplete)
    record { finish(held_reason: incomplete.text(@now)) }
  end

  def record
    @changes = []
    notified = []
    run = ApplicationRecord.transaction do
      version = LogMonitor.where(id: @monitor.id).pick(:updated_at)
      if version.nil? then nil
      elsif version != @version then finish(error: CHANGED_DURING_RUN)
      else
        yield.tap { notified = IntegrationNotification.monitor_changes(@monitor, @changes) }
      end
    end
    IntegrationNotification.schedule_ticks(notified)
    run
  end

  def finish(error: nil, held_reason: nil, firing: nil, matched: nil, logs_skipped: false)
    status = if error then "error" elsif held_reason then "held" else "ok" end
    next_run_in = status == "ok" ? @monitor.interval_minutes.minutes : 1.minute
    held_since = held_reason ? (@monitor.held_since || @now) : nil
    columns = { last_run_at: @now, last_error: error, next_run_at: @now + next_run_in, held_since: held_since }
    columns[:not_running_since] = not_running_since(status, held_since) unless error == CHANGED_DURING_RUN
    @monitor.update_columns(columns)
    @monitor.runs.create!(
      ran_at: @now, status: status, error: error, held_reason: held_reason, firing: firing, matched: matched,
      logs_skipped: logs_skipped,
      elapsed_ms: ((Process.clock_gettime(Process::CLOCK_MONOTONIC) - @started) * 1000).round
    )
  end

  def not_running_since(status, held_since)
    case status
    when "ok" then nil
    when "error" then @monitor.not_running_since || @now
    else @monitor.not_running_since || (held_since if held_since <= @now - LogMonitor::HOLD_MEANS_NOT_RUNNING_AFTER)
    end
  end
end
