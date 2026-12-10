# frozen_string_literal: true

class Overview
  RANGES = { "today" => 1, "7d" => 7, "30d" => 30 }.freeze
  DEFAULT_RANGE = "today"

  TIMEOUT_SECONDS = 3

  SECTIONS = %i[range event_store empty ingest_counts source_counts band rates daily projects spans sources health other_tools
                storage].freeze

  COLORED_PROJECTS = 7
  OTHER = "other"

  STALE_AFTER = 1.hour

  attr_reader :organization, :user, :range_name

  def self.range_name(name)
    RANGES.key?(name.to_s) ? name.to_s : DEFAULT_RANGE
  end

  def self.project_ref(project)
    { id: project.id, name: project.name, slug: project.slug }
  end

  def initialize(organization:, user:, range: DEFAULT_RANGE, today: Time.now.utc.to_date)
    @organization = organization
    @user = user
    @range_name = self.class.range_name(range)
    @to = today
    @from = today - (RANGES.fetch(@range_name) - 1)
  end

  def to_h
    sections = user.instance_admin? ? SECTIONS : SECTIONS - %i[storage]
    sections.index_with { |section| send(section) }
  end

  def range
    { name: range_name, from: @from.iso8601, to: @to.iso8601, days: RANGES.fetch(range_name), time_zone: "UTC" }
  end

  def event_store
    answer
    @unavailable ? { available: false, error: @unavailable } : { available: true }
  end

  def empty
    logs = if org_projects.empty? then true elsif answer then !answer["has_logs"] end
    { projects: org_projects.empty?, logs: logs }
  end

  def ingest_counts
    return unless answer

    since = answer["ingest_counts_since"]&.then { |time| Time.iso8601(time) }
    { since: since&.utc&.iso8601, starts_after_range: since.nil? || since > @from.to_time(:utc) }
  end

  def source_counts
    return unless answer

    since = answer["source_counts_since"]&.then { |day| Date.iso8601(day) }
    { since: since&.iso8601, starts_after_range: since.nil? || since > @from }
  end

  # Received → Kept → Stored: the bytes and Logs that arrived, what Log
  # processing kept of the range's days (Source counts) and what ClickHouse
  # holds of them, with the compression ratio, kept over stored bytes of
  # only the days that have Source counts and are still stored;
  # the Logs dropped between Received and Kept: unreadable, filtered out by
  # the Agent Project's key as not of a Captured repository, or dropped by
  # the Log transform; and the requests turned away beside it.
  def band
    return unless answer

    band = answer["band"]
    received, kept, stored = band["received"], band["kept"] || {}, band["stored"]
    {
      received: received.slice("logs", "bytes", "bytes_on_wire", "requests"),
      kept: { logs: kept["logs"].to_i, bytes: kept["bytes"].to_i },
      stored: stored.slice("logs", "bytes", "local_bytes", "bucket_bytes"),
      ratio: ratio(band["kept_counted_bytes"], band["stored_counted_bytes"]),
      unreadable_logs: band["unreadable_logs"],
      filtered_logs: band["filtered_logs"].to_i,
      dropped_by_transform: band["dropped_by_transform"].to_i,
      overloaded_requests: band["overloaded_requests"],
    }
  end

  def rates
    return unless answer

    rates = answer["rates"]
    rate = ->(r) { { average: r["average"], peak: r["peak"], peak_at: r["peak_at"] } }
    {
      seconds: rates["seconds"],
      logs: rate.(rates["logs"]),
      bytes: rate.(rates["bytes"]),
      requests: rate.(rates["requests"]),
      last_five_minutes: range_name == "today" ? rates["last_five_minutes"] : nil,
    }
  end

  def daily
    return unless answer

    days = Array(answer["days"]).map do |day|
      logs = series.to_h { |s| [ s[:key], 0 ] }
      Array(day["projects"]).each do |p|
        key = series_key(p["project_id"])
        logs[key] += p["received_logs"].to_i if key
      end
      {
        day: day["day"], logs: logs,
        received_bytes: day.dig("received", "bytes").to_i, stored_bytes: day.dig("stored", "bytes").to_i,
        logs_per_second: rate_of(day["logs_per_second"]),
      }
    end
    { series: series, days: days }
  end

  # One row per Project, in creation order: what it received, kept and
  # stored of the range, the ratio (kept over stored bytes of its days
  # that have Source counts and are still stored), the Logs the
  # Log transform dropped, the Logs filtered out as not of a Captured
  # repository, its share of the bytes received, its Logs a second, its Retention (the instance's when it
  # has none) and the Logs it keeps of every day, and when its last Log
  # arrived, stale when over an hour ago.
  def projects
    return unless answer

    total = answered_projects.values.sum { |p| p.dig("received", "bytes").to_i }
    org_projects.map do |project|
      got = answered_projects[project.id] || {}
      received, kept, stored = got.dig("received", "bytes").to_i, got.dig("kept", "bytes").to_i, got.dig("stored", "bytes").to_i
      all_days = got["all_days"] || {}
      last = got["last_log_at"]&.then { |time| Time.iso8601(time) }
      {
        **self.class.project_ref(project), color: color_of(project.id),
        logs: got.dig("received", "logs").to_i, received_bytes: received, kept_bytes: kept, stored_bytes: stored,
        ratio: ratio(got["kept_counted_bytes"], got["stored_counted_bytes"]), dropped_by_transform: got["dropped_by_transform"].to_i,
        filtered_logs: got["filtered_logs"].to_i,
        share: total.positive? ? (received.to_f / total).round(4) : nil,
        logs_per_second: rate_of(got["logs_per_second"]),
        retention_days: retention_of(project),
        retention_is_default: project.log_retention_days.nil?,
        oldest_day: all_days["oldest_day"],
        all_days: { logs: all_days["logs"].to_i, bytes: all_days["bytes"].to_i },
        last_log_at: last&.utc&.iso8601,
        stale: last && last < Time.now - STALE_AFTER,
        has_logs: all_days["logs"].to_i.positive? || last.present?,
      }
    end
  end

  def spans
    return unless answer

    count = ->(spans) { %w[received received_bytes stored stored_bytes].index_with { |key| spans.to_h[key].to_i } }
    total = count.(answer["spans"])
    rows = org_projects.filter_map do |project|
      got = count.(answered_projects.dig(project.id, "spans"))
      next unless got["received"].positive? || got["stored"].positive?

      { **self.class.project_ref(project), color: color_of(project.id), **got,
        retention_days: trace_retention_of(project), retention_is_default: project.trace_retention_days.nil? }
    end
    { **total.symbolize_keys, projects: rows }
  end

  def sources
    return unless answer

    kept = answer.dig("band", "kept") || {}
    sent = kept["logs"].to_i + answer.dig("band", "dropped_by_transform").to_i
    by_logs = Array(answer.dig("sources", "by_logs")).filter_map { |s| source_row(s) { |row| share(row[:sent], sent) } }
    by_bytes = Array(answer.dig("sources", "by_bytes")).filter_map { |s| source_row(s) { |row| share(row[:bytes], kept["bytes"]) } }
    { by_logs: by_logs, by_bytes: by_bytes }
  end

  def health
    Health.new(organization: organization, projects: org_projects, from: @from, to: @to, answer: answer).to_h
  end

  def other_tools
    return unless answer

    volume = org_projects.map { |p| [ answered_projects.dig(p.id, "received") || {}, retention_of(p) ] }
    spans = org_projects.map { |p| [ answered_projects.dig(p.id, "spans") || {}, trace_retention_of(p) ] }
    OtherTools.new(projects: volume, spans: spans, bytes_on_wire: answer.dig("band", "received", "bytes_on_wire"),
                   days: RANGES.fetch(range_name), seconds: answer.dig("rates", "seconds"),
                   stored: answer.dig("band", "stored") || {}).to_h
  end

  def storage
    return unless user.instance_admin?

    Storage.new(answer: answer).to_h
  end

  private

  def source_row(source)
    project = org_projects.find { |p| p.id == source["project_id"] }
    return unless project

    logs, dropped = source["logs"].to_i, source["dropped_by_transform"].to_i
    row = {
      project: { **self.class.project_ref(project), color: color_of(project.id) },
      service: source["service"].to_s, file: source["file"].to_s,
      logs: logs, bytes: source["bytes"].to_i, dropped_by_transform: dropped, sent: logs + dropped,
    }
    row.merge(share: yield(row))
  end

  def share(part, total)
    total.to_i.positive? ? (part.to_f / total.to_i).round(4) : nil
  end

  def ratio(kept, stored)
    stored.to_i.positive? ? (kept.to_f / stored.to_i).round(1) : nil
  end

  def org_projects
    @org_projects ||= organization.projects.order(:created_at, :id).to_a
  end

  def answered_projects
    @answered_projects ||= Array(answer["projects"]).index_by { |p| p["project_id"] }
  end

  def retention_of(project)
    project.log_retention_days || (@default_retention ||= InstanceSetting.current.default_log_retention_days)
  end

  def trace_retention_of(project)
    project.trace_retention_days || (@default_trace_retention ||= InstanceSetting.current.default_trace_retention_days)
  end

  def series
    @series ||= begin
      own, rest = org_projects.take(COLORED_PROJECTS), org_projects.drop(COLORED_PROJECTS)
      list = own.each_with_index.map do |project, i|
        { key: "project-#{project.id}", name: project.name, color: i + 1, project_ids: [ project.id ] }
      end
      list << { key: OTHER, name: "Other", color: COLORED_PROJECTS + 1, project_ids: rest.map(&:id) } if rest.any?
      list
    end
  end

  def series_key(project_id)
    series.find { |s| s[:project_ids].include?(project_id) }&.dig(:key)
  end

  def color_of(project_id)
    series.find { |s| s[:project_ids].include?(project_id) }&.dig(:color)
  end

  def rate_of(rate)
    rate ||= {}
    { average: rate["average"].to_f, peak: rate["peak"].to_i, peak_at: rate["peak_at"] }
  end

  def answer
    return @answer if defined?(@answer)

    @answer = org_projects.empty? ? nil : EventStore.overview!(
      project_ids: org_projects.map(&:id), from: @from, to: @to,
      include_storage: user.instance_admin?, read_timeout: TIMEOUT_SECONDS
    )
  rescue EventStore::Unavailable, EventStore::Rejected => e
    Rails.logger.error("Overview: #{e.message}")
    @unavailable = "EventStore's numbers are unavailable: #{unavailable_reason(e)}"
    @answer = nil
  end

  def unavailable_reason(error)
    body = error.respond_to?(:body) ? error.body : nil
    return EventStore.error_text(body) if body.present?

    error.message.include?("connection error") ? "EventStore can't be reached." : error.message
  end
end
