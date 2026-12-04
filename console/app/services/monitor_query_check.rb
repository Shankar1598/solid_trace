# frozen_string_literal: true

class MonitorQueryCheck
  SUMMARIZE = "must end in a summarize that gives one number per group, such as " \
    "| summarize count() by service, for a Threshold monitor to compare with its threshold"

  def self.call(monitor, now: Time.current)
    new(monitor, now).call
  end

  def initialize(monitor, now)
    @monitor = monitor
    @now = now
  end

  def call
    return check_sql if @monitor.language_sql?

    validation = EventStore.validate_logs_query(project_id: @monitor.project_id, query: @monitor.query)
    return query_errors(validation) if Array(validation["errors"]).any?

    filters = Array(validation["parameters"])
    return add("can't name a filter. Filters (#{filters.map { |name| "$#{name}" }.join(', ')}) work only on Dashboard Charts") if filters.any?

    @monitor.kind_threshold? ? check_threshold(validation) : check_match
  rescue EventStore::Rejected => e
    query_errors(e.body)
  rescue EventStore::SQLQueriesOff
    @monitor.errors.add(:base, LogMonitor::SQL_QUERIES_OFF)
  rescue EventStore::TimedOut => e
    add("took longer than #{timeout_seconds} s to run: #{EventStore.error_text(e.body)}")
  rescue EventStore::Unavailable => e
    Rails.logger.error(e.message)
    add("could not be checked, as EventStore is unavailable. Try again shortly.")
  end

  private

  def check_sql
    return @monitor.errors.add(:base, LogMonitor::SQL_QUERIES_OFF) unless InstanceSetting.current.sql_queries_enabled?

    from, to = @monitor.window(@now)
    answer = EventStore.run_logs_sql(
      project_id: @monitor.project_id, sql: @monitor.query, from: from, to: to, timeout_seconds: timeout_seconds
    )
    filters = Array(answer["parameters"])
    return add("can't name a filter. Filters (#{filters.map { |name| "{#{name}}" }.join(', ')}) work only on Dashboard Charts") if filters.any?

    check_columns(answer.dig("table", "columns") || [])
  rescue EventStore::Rejected => e
    add("can't run: #{EventStore.error_text(e.body)}")
  end

  def timeout_seconds
    @monitor.language_sql? ? LogMonitor::SQL_READ_TIMEOUT_SECONDS : LogMonitor::RUN_TIMEOUT_SECONDS
  end

  def check_threshold(validation)
    return add(SUMMARIZE) unless ends_in_summarize?(Array(validation["stages"]).last)

    from, to = @monitor.window(@now)
    answer = EventStore.query_logs(
      project_id: @monitor.project_id, query: @monitor.query, from: from, to: to,
      timeout_seconds: LogMonitor::RUN_TIMEOUT_SECONDS
    )
    return add(SUMMARIZE) unless answer["table"]

    check_columns(answer["table"]["columns"] || [])
  end

  def ends_in_summarize?(stage)
    return false unless stage

    lines = @monitor.query.split("\n", -1)
    offset = lines.first(stage["line"] - 1).sum { |line| line.length + 1 } + stage["column"] - 1
    @monitor.query[offset..].to_s.match?(/\A(summarize|count)\b/)
  end

  def check_columns(columns)
    numbers = columns.select { |column| column["type"] == "number" }.map { |column| column["name"] }
    bins = columns.select { |column| column["bin_seconds"].present? }.map { |column| column["name"] }
    if numbers.size != 1
      add("must give exactly one number per group to compare with the threshold, " \
        "but gives #{numbers.size}#{numbers.any? ? " (#{numbers.join(', ')})" : ''}. " \
        "A number to group by can be turned into text with #{@monitor.language_sql? ? 'toString()' : 'tostring()'}")
    elsif bins.any?
      add("can't group by a time bin (#{bins.join(', ')}): a Threshold monitor compares one number " \
        "per group over its whole range. Remove the bin from the summarize's by")
    end
  end

  def check_match
    answer = EventStore.logs_ingested_after(
      project_id: @monitor.project_id, query: @monitor.query, after_batch: "",
      timeout_seconds: LogMonitor::RUN_TIMEOUT_SECONDS
    )
    @monitor.arm(answer["ingest_cursor"], @now) if @monitor.arm?
  end

  def query_errors(body)
    EventStore.mistakes(body).each { |mistake| add(mistake) }
  end

  def add(message)
    @monitor.errors.add(@monitor.text_attribute, message)
  end
end
