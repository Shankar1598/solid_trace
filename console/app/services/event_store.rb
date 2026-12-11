# frozen_string_literal: true

require "net/http"
require "rest-client"
require "json"

class EventStore
  class Unavailable < StandardError
    attr_reader :body

    def initialize(message = nil, body: nil)
      @body = body
      super(message)
    end
  end

  class NotFound < Unavailable; end

  class Rejected < StandardError
    attr_reader :body

    def initialize(body)
      @body = body
      super("EventStore rejected the request: #{body}")
    end
  end

  class TimedOut < Unavailable
    def initialize(body)
      super("EventStore stopped the run at its timeout: #{body}", body: body)
    end
  end

  class SQLQueriesOff < StandardError
    def initialize(message = "SQL queries are turned off on this instance.")
      super
    end
  end

  class Incomplete < StandardError
    LOG_PROCESSING_BEHIND = "log_processing_behind"
    INGEST_GAP = "ingest_gap"

    attr_reader :reason, :behind_seconds, :held_until

    def initialize(facts)
      @reason = facts["reason"].to_s
      @behind_seconds = facts["behind_seconds"]&.to_i
      @held_until = facts["until"].presence && Time.iso8601(facts["until"])
      super("The Project's Logs are not complete: #{facts.to_json}")
    end

    def text(now)
      case reason
      when LOG_PROCESSING_BEHIND
        "Waiting for Log processing: it is #{minutes_text(behind_seconds.to_i)} behind."
      when INGEST_GAP
        left = held_until && ": #{minutes_text(held_until - now)} more"
        "Waiting for the senders' Logs after EventStore's restart#{left}."
      else
        "Waiting until EventStore has all the Project's Logs (#{reason})."
      end
    end

    private

    def minutes_text(seconds)
      minutes = [ (seconds / 60.0).ceil, 1 ].max
      "#{minutes} #{'minute'.pluralize(minutes)}"
    end
  end

  TIMEOUT_GRACE_SECONDS = 5

  LOG_ID = /\A\h{8}-\h{4}-\h{4}-\h{4}-\h{12}\z/

  DEFAULT_URL = "http://127.0.0.1:4100"
  DEFAULT_INGEST_URL = "http://127.0.0.1:4000"

  def self.base_url
    ENV.fetch("EVENT_STORE_URL", DEFAULT_URL)
  end

  def self.ingest_url
    ENV.fetch("EVENT_STORE_INGEST_URL", DEFAULT_INGEST_URL)
  end

  class << self
    def get_event(project_id:, event_uuid:)
      url = "#{base_url}/api/#{project_id}/events/#{event_uuid}"
      make_request(url)
    end

    def query_events!(project_id:, params: {})
      request!("#{base_url}/api/#{project_id}/events", params: params, not_found: [])
    end

    def query_event_with_context!(project_id:, params: {})
      request!("#{base_url}/api/#{project_id}/events/context", params: params)
    end

    def count_events(project_id:, params: {})
      count_events!(project_id: project_id, params: params)
    rescue Unavailable => e
      Rails.logger.error(e.message)
      0
    end

    def config
      execute!(method: :get, url: "#{base_url}/config", headers: { accept: :json }, open_timeout: 2, read_timeout: 3)
    end

    def count_events!(project_id:, params: {})
      url = "#{base_url}/api/#{project_id}/events/count"
      request!(url, params: params, not_found: { "count" => 0 })["count"]
    end

    def overview!(project_ids:, from:, to:, include_storage: false, read_timeout: 3)
      body = { project_ids: project_ids, from: from.iso8601, to: to.iso8601, include_storage: include_storage }
      post!("#{base_url}/overview", body, read_timeout: read_timeout, open_timeout: read_timeout)
    end

    def volumes!(project_ids:, read_timeout: 3)
      post!("#{base_url}/volumes", { project_ids: project_ids }, read_timeout: read_timeout, open_timeout: read_timeout)
    end

    def trace!(project_ids:, trace_id:, time: nil, read_timeout: 10)
      body = { project_ids: project_ids, trace_id: trace_id, time: time&.utc&.iso8601(3) }.compact
      post!("#{base_url}/trace", body, read_timeout: read_timeout, open_timeout: 3)
    end

    def transactions!(project_id:, from:, to:, environment: nil, read_timeout: 10)
      body = { from: utc(from), to: utc(to), environment: environment.to_s }
      post!("#{base_url}/api/#{project_id}/transactions", body, read_timeout: read_timeout, open_timeout: 3)
    end

    def agent_sessions!(project_id:, from:, to:, user_id: nil, repository: nil, project: nil, run: nil, also_runs: nil, sort: nil,
                        direction: nil, limit: nil, read_timeout: 10)
      body = { from: utc(from), to: utc(to), user_id: user_id, repository: repository, project: project, run: run,
               also_runs: also_runs.presence, sort: sort, direction: direction, limit: limit }.compact
      post!("#{base_url}/api/#{project_id}/agent-sessions", body, read_timeout: read_timeout, open_timeout: 3)
    end

    def agent_sessions_by_id!(project_id:, session_ids:, read_timeout: 10)
      post!("#{base_url}/api/#{project_id}/agent-sessions/by-id", { session_ids: session_ids }, read_timeout: read_timeout, open_timeout: 3)
    end

    def agent_session!(project_id:, id:, path: nil, cursor: nil, from: nil, limit: nil, search: nil, order: nil, read_timeout: 10)
      body = { path: path, cursor: cursor, from: from, limit: limit, search: search, order: order }.compact
      post!("#{base_url}/api/#{project_id}/agent-sessions/#{ERB::Util.url_encode(id)}", body, read_timeout: read_timeout, open_timeout: 3)
    end

    def agent_session_line!(project_id:, id:, path:, version:, offset:, read_timeout: 10)
      body = { path: path, version: version, offset: offset }
      post!("#{base_url}/api/#{project_id}/agent-sessions/#{ERB::Util.url_encode(id)}/line", body, read_timeout: read_timeout, open_timeout: 3)
    end

    def review_records!(project_id:, limit: nil, read_timeout: 10)
      post!("#{base_url}/api/#{project_id}/review-records", { limit: limit }.compact, read_timeout: read_timeout, open_timeout: 3)
    end

    def review_record!(project_id:, key: nil, id: nil, read_timeout: 10)
      body = { key: key, id: id }.compact
      post!("#{base_url}/api/#{project_id}/review-records/record", body, read_timeout: read_timeout, open_timeout: 3)
    end

    def session_review_records!(project_id:, session_ids:, read_timeout: 10)
      post!("#{base_url}/api/#{project_id}/review-records/sessions", { session_ids: session_ids }, read_timeout: read_timeout, open_timeout: 3)
    end

    def runs!(project_id:, from:, to:, project: nil, state: nil, limit: nil, waiting_reports: nil, read_timeout: 10)
      body = { from: utc(from), to: utc(to), project: project, state: state, limit: limit, waiting_reports: waiting_reports }.compact
      post!("#{base_url}/api/#{project_id}/runs", body, read_timeout: read_timeout, open_timeout: 3)
    end

    def run!(project_id:, run_id:)
      request!("#{base_url}/api/#{project_id}/runs/#{ERB::Util.url_encode(run_id)}")
    end

    def agent_artifacts!(project_id:, session_id:, path:, read_timeout: 10)
      url = "#{base_url}/api/#{project_id}/agent-sessions/#{ERB::Util.url_encode(session_id)}/artifacts"
      response = RestClient::Request.execute(method: :get, url: url, headers: { params: { path: path } },
        read_timeout: read_timeout, open_timeout: 3)
      [ response.body, response.headers[:content_type].presence || "application/octet-stream" ]
    rescue RestClient::BadRequest => e
      raise Rejected, parse_body(e.response&.body)
    rescue RestClient::NotFound => e
      raise NotFound.new("EventStore error: 404 - #{e.response&.body}", body: parse_body(e.response&.body))
    rescue RestClient::Exceptions::Timeout => e
      raise Unavailable, timed_out_message(e, { read_timeout: read_timeout, open_timeout: 3 })
    rescue RestClient::ExceptionWithResponse => e
      raise Unavailable, "EventStore error: #{e.response&.code} - #{e.response&.body}"
    rescue StandardError => e
      raise Unavailable, "EventStore connection error: #{e.message}"
    end

    def artifact_content(id:, range: nil, &block)
      uri = URI("#{base_url}/artifacts/#{ERB::Util.url_encode(id)}/content")
      request = Net::HTTP::Get.new(uri, "Accept-Encoding" => "identity")
      request["Range"] = range if range.present?
      Net::HTTP.start(uri.host, uri.port, open_timeout: 3, read_timeout: 30, ignore_eof: false) { |http| http.request(request, &block) }
    rescue SocketError, SystemCallError, IOError, Net::OpenTimeout, Net::ReadTimeout => e
      raise Unavailable, "EventStore connection error: #{e.message}"
    end

    # A nil caption keeps the caption, and a nil text keeps the file.
    def change_artifact!(id:, caption: nil, text: nil)
      query = caption.nil? ? "" : "?#{URI.encode_www_form(caption: caption)}"
      artifact_write!(method: :patch, url: "#{artifact_url(id)}#{query}", payload: text.to_s)
    end

    def delete_artifact!(id:, user_id:)
      artifact_write!(method: :delete, url: "#{artifact_url(id)}?#{URI.encode_www_form(user_id: user_id)}")
    end

    def transaction!(project_id:, name:, from:, to:, environment: nil, read_timeout: 10)
      body = { name: name, from: utc(from), to: utc(to), environment: environment.to_s }
      post!("#{base_url}/api/#{project_id}/transaction", body, read_timeout: read_timeout, open_timeout: 3)
    end

    def query_logs(project_id:, query:, from:, to:, cursor: nil, limit: nil, totals: false, timeout_seconds: nil, parameters: nil,
                   check_budget: false, force: false, estimate: false, replaces_reads_of: nil, hold_if_incomplete: false)
      body = { query: query, from: utc(from), to: utc(to) }
      body[:hold_if_incomplete] = true if hold_if_incomplete
      body[:cursor] = cursor if cursor.present?
      body[:limit] = limit if limit
      body[:totals] = true if totals
      body[:timeout_seconds] = timeout_seconds if timeout_seconds
      body[:parameters] = parameters if parameters.present?
      body.merge!(budget_body(check_budget: check_budget, force: force, estimate: estimate, replaces_reads_of: replaces_reads_of))
      answer = CallTimings.log_read("query", project_id: project_id, query: query, from: from, to: to) do
        post!("#{base_url}/api/#{project_id}/logs/query", body, read_timeout: read_timeout(timeout_seconds))
      end
      complete!(answer)
    end

    def logs_ingested_after(project_id:, query:, after_batch:, limit: nil, timeout_seconds: nil)
      body = { query: query, after_batch: after_batch.to_s }
      body[:limit] = limit if limit
      body[:timeout_seconds] = timeout_seconds if timeout_seconds
      CallTimings.log_read("match", project_id: project_id, query: query) do
        post!("#{base_url}/api/#{project_id}/logs/query", body, read_timeout: read_timeout(timeout_seconds))
      end
    end

    def error_text(body)
      return body.to_s unless body.is_a?(Hash)

      messages = Array(body["errors"]).filter_map { |error| error.is_a?(Hash) ? error["message"] : error.to_s }
      messages << body["error"] if body["error"].present?
      messages.any? ? messages.join("; ") : body.to_json
    end

    def events_unavailable_text(error)
      error.body ? error_text(error.body) : "Events can't be read now: EventStore can't be reached."
    end

    def mistakes(body)
      errors = body.is_a?(Hash) ? Array(body["errors"]).select { |error| error.is_a?(Hash) } : []
      return [ error_text(body) ] if errors.empty?

      errors.map do |error|
        error["line"] ? "line #{error['line']}, column #{error['column']}: #{error['message']}" : error["message"].to_s
      end
    end

    def logs_histogram(project_id:, query:, from:, to:, bucket_seconds: nil, timeout_seconds: nil, check_budget: false, force: false,
                       replaces_reads_of: nil)
      body = { query: query, from: utc(from), to: utc(to) }
      body[:bucket_seconds] = bucket_seconds if bucket_seconds
      body[:timeout_seconds] = timeout_seconds if timeout_seconds
      body.merge!(budget_body(check_budget: check_budget, force: force, replaces_reads_of: replaces_reads_of))
      CallTimings.log_read("histogram", project_id: project_id, query: query, from: from, to: to) do
        post!("#{base_url}/api/#{project_id}/logs/histogram", body, read_timeout: read_timeout(timeout_seconds))
      end
    end

    def validate_logs_query(project_id:, query:)
      post!("#{base_url}/api/#{project_id}/logs/validate", { query: query })
    end

    def get_log(project_id:, log_id:, time: nil)
      return unless LOG_ID.match?(log_id.to_s)

      params = time.present? ? { time: time } : {}
      request!("#{base_url}/api/#{project_id}/logs/#{log_id}", params: params)
    end

    def logs_fields(project_id:, from:, to:, limit: nil)
      params = { from: utc(from), to: utc(to) }
      params[:limit] = limit if limit
      get!("#{base_url}/api/#{project_id}/logs/fields", params)
    end

    def readable_logs_sql(project_id:, query:, from:, to:)
      refuse_sql_unless_enabled!
      post!("#{base_url}/api/#{project_id}/logs/readable-sql", { query: query, from: utc(from), to: utc(to) }, sql: true)
    end

    def run_logs_sql(project_id:, sql:, from:, to:, timeout_seconds: nil, parameters: nil, hold_if_incomplete: false)
      answer = CallTimings.log_read("sql", project_id: project_id, query: sql, from: from, to: to) do
        refuse_sql_unless_enabled!
        body = { sql: sql, from: utc(from), to: utc(to) }
        body[:timeout_seconds] = timeout_seconds if timeout_seconds
        body[:parameters] = parameters if parameters.present?
        body[:hold_if_incomplete] = true if hold_if_incomplete
        post!("#{base_url}/api/#{project_id}/logs/sql", body, sql: true, read_timeout: read_timeout(timeout_seconds))
      end
      complete!(answer)
    end

    def check_log_transform(project_id:, program:)
      post!("#{base_url}/api/#{project_id}/logs/transform/check", { program: program })
    end

    def check_redaction_patterns(patterns:)
      post!("#{base_url}/redaction-patterns/check", { patterns: patterns })
    end

    def preview_log_transform(project_id:, program:, logs: nil)
      body = { program: program }
      body[:logs] = logs if logs
      post!("#{base_url}/api/#{project_id}/logs/transform/preview", body)
    end

    def log_transform_stats(project_id:)
      get!("#{base_url}/api/#{project_id}/logs/transform/stats", {})
    end

    def ingest_logs(project_id:, key:, logs:)
      post!("#{ingest_url}/api/#{project_id}/logs", logs, headers: { authorization: "Bearer #{key}" }, read_timeout: 10)
    end

    private

    def complete!(answer)
      raise Incomplete, answer["incomplete"] if answer.is_a?(Hash) && answer["incomplete"].is_a?(Hash)

      answer
    end

    def refuse_sql_unless_enabled!
      raise SQLQueriesOff unless InstanceSetting.current.sql_queries_enabled?
    end

    def utc(time)
      time.utc.iso8601(3)
    end

    def budget_body(check_budget: false, force: false, estimate: false, replaces_reads_of: nil)
      { check_budget: check_budget, force: force, estimate: estimate, replaces_reads_of: replaces_reads_of }.select { |_, value| value }
    end

    def read_timeout(timeout_seconds)
      timeout_seconds && (timeout_seconds + TIMEOUT_GRACE_SECONDS)
    end

    def post!(url, body, sql: false, headers: {}, **timeouts)
      execute!(
        sql: sql, method: :post, url: url, payload: body.to_json,
        headers: { content_type: :json, accept: :json, **call_timing_headers, **headers }, **timeouts
      )
    end

    # For a read CallTimings times, asks EventStore to log the SQL it runs,
    # with the request id and user of the read's call timing. The name is
    # percent-encoded, as a header can't hold every character a name can.
    def call_timing_headers
      return {} unless CallTimings.logged_read?

      user = CallTimings.user
      {
        "X-Log-SQL" => "1", "X-Request-Id" => CallTimings::Context.request_id,
        "X-User-Email" => user&.email, "X-User-Name" => user&.name&.then { |name| ERB::Util.url_encode(name) },
      }.compact
    end

    def get!(url, params)
      execute!(method: :get, url: url, headers: { accept: :json, params: params })
    end

    def artifact_url(id)
      "#{base_url}/artifacts/#{ERB::Util.url_encode(id)}"
    end

    # EventStore's refusal of a change says what to do, as a Rejected.
    def artifact_write!(**request)
      request = { headers: { content_type: "application/octet-stream", accept: :json }, open_timeout: 3, read_timeout: 60, **request }
      JSON.parse(RestClient::Request.execute(**request).body)
    rescue RestClient::BadRequest, RestClient::Conflict, RestClient::Gone, RestClient::PayloadTooLarge, RestClient::UnsupportedMediaType => e
      raise Rejected, parse_body(e.response&.body)
    rescue RestClient::NotFound => e
      raise NotFound.new("EventStore error: 404 - #{e.response&.body}", body: parse_body(e.response&.body))
    rescue RestClient::Exceptions::Timeout => e
      raise Unavailable, timed_out_message(e, request)
    rescue RestClient::ExceptionWithResponse => e
      raise Unavailable, "EventStore error: #{e.response&.code} - #{e.response&.body}"
    rescue StandardError => e
      raise Unavailable, "EventStore connection error: #{e.message}"
    end

    def execute!(sql: false, **request)
      JSON.parse(RestClient::Request.execute(**request).body)
    rescue RestClient::BadRequest => e
      raise Rejected, parse_body(e.response&.body)
    rescue RestClient::Forbidden => e
      raise SQLQueriesOff if sql

      raise Unavailable, "EventStore error: 403 - #{e.response&.body}"
    rescue RestClient::GatewayTimeout => e
      raise TimedOut, parse_body(e.response&.body)
    rescue RestClient::NotFound => e
      raise NotFound.new("EventStore error: 404 - #{e.response&.body}", body: parse_body(e.response&.body))
    rescue RestClient::Exceptions::Timeout => e
      # Before ExceptionWithResponse, which a timeout is too, with no response.
      raise Unavailable, timed_out_message(e, request)
    rescue RestClient::ExceptionWithResponse => e
      raise Unavailable, "EventStore error: #{e.response&.code} - #{e.response&.body}"
    rescue StandardError => e
      raise Unavailable, "EventStore connection error: #{e.message}"
    end

    def timed_out_message(error, request)
      opening = error.is_a?(RestClient::Exceptions::OpenTimeout)
      seconds = opening ? request[:open_timeout] : request[:read_timeout]
      [ "EventStore timed out", seconds && "after #{seconds}s", opening ? "connecting" : "answering" ].compact.join(" ")
    end

    def parse_body(body)
      JSON.parse(body.to_s)
    rescue JSON::ParserError
      { "error" => body.to_s }
    end

    def make_request(url, params: {}, default: nil)
      request!(url, params: params, not_found: default)
    rescue Unavailable => e
      Rails.logger.error(e.message)
      default
    end

    def request!(url, params: {}, not_found: nil)
      response = RestClient.get(url, params: params)
      JSON.parse(response.body)
    rescue RestClient::NotFound
      not_found
    rescue RestClient::ExceptionWithResponse => e
      body = e.response&.body
      raise Unavailable.new("EventStore error: #{e.response&.code} - #{body}", body: body.presence && parse_body(body))
    rescue StandardError => e
      raise Unavailable, "EventStore connection error: #{e.message}"
    end
  end

  def initialize(issue)
    @issue = issue
    @fingerprint_ids = issue.issue_fingerprint_ids
    @project_id = issue.project_id
    @limit = 20
    @offset = 0
    @order_dir = "DESC"
    @timestamp_filter = nil
    @timestamp_op = nil
    @uuid_filter = nil
  end

  def where_uuid(uuid)
    @uuid_filter = uuid
    self
  end

  def order(direction)
    @order_dir = direction == :asc ? "ASC" : "DESC"
    self
  end

  def limit(limit)
    @limit = limit
    self
  end

  def offset(offset)
    @offset = offset
    self
  end

  def newer_than(timestamp)
    @timestamp_filter = timestamp
    @timestamp_op = ">"
    self
  end

  def older_than(timestamp)
    @timestamp_filter = timestamp
    @timestamp_op = "<"
    self
  end

  def all
    all!
  rescue Unavailable => e
    Rails.logger.error(e.message)
    []
  end

  def all!
    return [] if @fingerprint_ids.empty? && @uuid_filter.nil?

    project_id = resolve_project_id
    return [] unless project_id

    params = {
      limit: @limit,
      offset: @offset,
      sort: @order_dir == "DESC" ? "desc" : "asc",
    }

    if @uuid_filter
      params[:uuid] = @uuid_filter
    else
      params[:fingerprint_ids] = @fingerprint_ids.join(",")
    end

    params.merge!(timestamp_params)

    events_data = self.class.query_events!(project_id: project_id, params: params)
    events_data.map { |attrs| build_event(attrs) }
  end

  def count
    count!
  rescue Unavailable => e
    Rails.logger.error(e.message)
    0
  end

  def count!
    return 0 if @fingerprint_ids.empty?

    project_id = resolve_project_id
    return 0 unless project_id

    params = { fingerprint_ids: @fingerprint_ids.join(",") }.merge(timestamp_params)
    self.class.count_events!(project_id: project_id, params: params)
  end

  def first
    limit(1).all.first
  end

  def get_event_with_context
    get_event_with_context!
  rescue Unavailable => e
    Rails.logger.error(e.message)
    nil
  end

  def get_event_with_context!
    return nil if @fingerprint_ids.empty? && @uuid_filter.nil?

    project_id = resolve_project_id
    return nil unless project_id

    params = { fingerprint_ids: @fingerprint_ids.join(",") }
    params[:uuid] = @uuid_filter if @uuid_filter

    response = self.class.query_event_with_context!(project_id: project_id, params: params)
    return nil unless response

    {
      event: build_event(response["event"]),
      prev_uuid: response["prev_uuid"].presence,
      next_uuid: response["next_uuid"].presence,
    }
  end

  private

  def timestamp_params
    return {} unless @timestamp_filter

    case @timestamp_op
    when ">" then { newer_than: @timestamp_filter.iso8601 }
    when "<" then { older_than: @timestamp_filter.iso8601 }
    else {}
    end
  end

  def resolve_project_id
    @project_id
  end

  def build_event(attrs)
    Event.new(
      uuid: attrs["uuid"],
      project_id: attrs["project_id"],
      issue_fingerprint_id: attrs["issue_fingerprint_id"],
      environment: attrs["environment"],
      timestamp: Time.parse(attrs["timestamp"]),
      tags: attrs["tags"] || {}
    )
  end
end
