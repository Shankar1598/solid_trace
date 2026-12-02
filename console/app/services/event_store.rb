# frozen_string_literal: true

require "net/http"
require "rest-client"
require "json"

class EventStore
  # EventStore could not answer: an error response, a connection error, a
  # timeout or an unreadable body. body is the error body EventStore answered
  # with (its JSON, or {"error" => text}), or nil when it didn't answer.
  class Unavailable < StandardError
    attr_reader :body

    def initialize(message = nil, body: nil)
      @body = body
      super(message)
    end
  end

  # EventStore has no such thing: a 404, such as an Agent session that the
  # Agent Project does not have. An Unavailable, so callers that do not ask
  # for it treat it as any other failure.
  class NotFound < Unavailable; end

  # EventStore refused a request it could read, such as a Query with
  # mistakes: a 400 whose JSON body says why.
  class Rejected < StandardError
    attr_reader :body

    def initialize(body)
      @body = body
      super("EventStore rejected the request: #{body}")
    end
  end

  # EventStore stopped a run at the timeout_seconds it was given: a 504 whose
  # JSON body says so. An Unavailable, so callers that give no timeout treat
  # it as any other failure.
  class TimedOut < Unavailable
    def initialize(body)
      super("EventStore stopped the run at its timeout: #{body}", body: body)
    end
  end

  # SQL queries are off on this instance (InstanceSetting#sql_queries_enabled),
  # so Console refuses them before asking EventStore, and EventStore refuses
  # them too (ADR 0003).
  class SQLQueriesOff < StandardError
    def initialize(message = "SQL queries are turned off on this instance.")
      super
    end
  end

  # EventStore did not run a Query or SQL sent with hold_if_incomplete,
  # because the Project's Logs in ClickHouse are not complete. Its answer is
  # a 200 with "incomplete" in place of a table. reason is
  # "log_processing_behind" or "ingest_gap". With log_processing_behind,
  # behind_seconds is the age of the Project's oldest Log batch that waits
  # for Log processing. With ingest_gap, held_until is when EventStore stops
  # its hold. During the hold, the senders send the Logs that they kept
  # while its ingest was down.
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

    # Why a run is held at now, as the Monitor's page and MCP show it.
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

    # seconds in whole minutes, rounded up, at least 1: "1 minute", "5 minutes".
    def minutes_text(seconds)
      minutes = [ (seconds / 60.0).ceil, 1 ].max
      "#{minutes} #{'minute'.pluralize(minutes)}"
    end
  end

  # How much longer than a run's timeout_seconds Console waits for EventStore
  # to answer.
  TIMEOUT_GRACE_SECONDS = 5

  # A Log's id: a UUID.
  LOG_ID = /\A\h{8}-\h{4}-\h{4}-\h{4}-\h{12}\z/

  # Where Console reaches EventStore's query API and its ingest when
  # EVENT_STORE_URL and EVENT_STORE_INGEST_URL are unset.
  DEFAULT_URL = "http://127.0.0.1:4100"
  DEFAULT_INGEST_URL = "http://127.0.0.1:4000"

  # The event store's query API, which listens on loopback only.
  def self.base_url
    ENV.fetch("EVENT_STORE_URL", DEFAULT_URL)
  end

  # The event store's ingest, where SDKs and shippers send, as Console
  # reaches it.
  def self.ingest_url
    ENV.fetch("EVENT_STORE_INGEST_URL", DEFAULT_INGEST_URL)
  end

  # ============================================================================
  # Class Methods - Direct API Access
  # ============================================================================

  class << self
    def get_event(project_id:, event_uuid:)
      url = "#{base_url}/api/#{project_id}/events/#{event_uuid}"
      make_request(url)
    end

    # Raises Unavailable when EventStore cannot answer, such as its 503
    # while it can't read Events.
    def query_events!(project_id:, params: {})
      request!("#{base_url}/api/#{project_id}/events", params: params, not_found: [])
    end

    # Raises Unavailable when EventStore cannot answer, as query_events! does.
    def query_event_with_context!(project_id:, params: {})
      request!("#{base_url}/api/#{project_id}/events/context", params: params)
    end

    def count_events(project_id:, params: {})
      count_events!(project_id: project_id, params: params)
    rescue Unavailable => e
      Rails.logger.error(e.message)
      0
    end

    # The config EventStore loaded at start (its GET /config), with each
    # secret only as whether it's set. Raises Unavailable when EventStore
    # can't answer within a few seconds, or is a release without /config.
    def config
      execute!(method: :get, url: "#{base_url}/config", headers: { accept: :json }, open_timeout: 2, read_timeout: 3)
    end

    # Like count_events, but raises Unavailable instead of counting 0 when
    # EventStore cannot answer.
    def count_events!(project_id:, params: {})
      url = "#{base_url}/api/#{project_id}/events/count"
      request!(url, params: params, not_found: { "count" => 0 })["count"]
    end

    # The Overview of an Organization's Projects over the UTC days from to to
    # (Dates), as EventStore's POST /overview answers it: what arrived, from
    # Ingest counts, and what is stored. With include_storage it also answers
    # the install's Storage. Raises Unavailable when EventStore can't answer
    # within read_timeout seconds.
    def overview!(project_ids:, from:, to:, include_storage: false, read_timeout: 3)
      body = { project_ids: project_ids, from: from.iso8601, to: to.iso8601, include_storage: include_storage }
      post!("#{base_url}/overview", body, read_timeout: read_timeout, open_timeout: read_timeout)
    end

    # Each Project of project_ids' volume over the last 24 hours, from the
    # counts, as EventStore's POST /volumes answers it: {"projects" =>
    # [{"project_id", "logs_per_hour", "bytes_per_hour", "files"}]} in the
    # order of project_ids. Raises Unavailable when EventStore can't answer
    # within read_timeout seconds.
    def volumes!(project_ids:, read_timeout: 3)
      post!("#{base_url}/volumes", { project_ids: project_ids }, read_timeout: read_timeout, open_timeout: read_timeout)
    end

    # A trace among project_ids', an Organization's, as EventStore's POST
    # /trace answers it: {"trace_id", "spans" => [...] in start order,
    # "logs" => [...] in time order, "more_logs", "logs_from", "logs_to",
    # "issues" => [{"issue_fingerprint_id", "project_id", "events"}]}. time,
    # a Time, is when the trace happened, for one with no Spans. Raises
    # Unavailable when EventStore can't answer within read_timeout seconds.
    def trace!(project_ids:, trace_id:, time: nil, read_timeout: 10)
      body = { project_ids: project_ids, trace_id: trace_id, time: time&.utc&.iso8601(3) }.compact
      post!("#{base_url}/trace", body, read_timeout: read_timeout, open_timeout: 3)
    end

    # A Project's Transactions by name over [from, to), in environment or
    # every one when it's blank, as EventStore's POST /transactions answers
    # them: {"environments", "transactions" => [...]}, each name's numbers
    # with its "previous" period's. Raises Unavailable when EventStore can't
    # answer within read_timeout seconds.
    def transactions!(project_id:, from:, to:, environment: nil, read_timeout: 10)
      body = { from: utc(from), to: utc(to), environment: environment.to_s }
      post!("#{base_url}/api/#{project_id}/transactions", body, read_timeout: read_timeout, open_timeout: 3)
    end

    # The Agent sessions of an Agent Project with activity in [from, to],
    # that the filters select (nil selects all), as EventStore's POST
    # /agent-sessions answers them: {"agent_sessions" => [...] in the order
    # of sort and direction (latest activity first when nil), the first
    # limit, "totals" of all that the filters select, "more",
    # "repositories"}. also_runs, at most 500 Run ids, adds the Agent
    # sessions of these Runs with any activity time, from which the filters
    # select too. run is "run", "none" or nil; sort is last, start,
    # tokens, cost or nil; direction is desc, asc or nil. Raises
    # Unavailable as transactions! does.
    def agent_sessions!(project_id:, from:, to:, user_id: nil, repository: nil, project: nil, run: nil, also_runs: nil, sort: nil,
                        direction: nil, limit: nil, read_timeout: 10)
      body = { from: utc(from), to: utc(to), user_id: user_id, repository: repository, project: project, run: run,
               also_runs: also_runs.presence, sort: sort, direction: direction, limit: limit }.compact
      post!("#{base_url}/api/#{project_id}/agent-sessions", body, read_timeout: read_timeout, open_timeout: 3)
    end

    # The Agent sessions of session_ids (at most 500) that an Agent Project
    # has, as EventStore's POST /agent-sessions/by-id answers them:
    # {"agent_sessions" => [...], each a row of agent_sessions!}, latest
    # activity first. Raises Unavailable as transactions! does.
    def agent_sessions_by_id!(project_id:, session_ids:, read_timeout: 10)
      post!("#{base_url}/api/#{project_id}/agent-sessions/by-id", { session_ids: session_ids }, read_timeout: read_timeout, open_timeout: 3)
    end

    # One Agent session of an Agent Project, as EventStore's POST
    # /agent-sessions/:id answers it: {"agent_session" => its totals, as a
    # row of agent_sessions!, "subagents", "steps" => one page of the
    # timeline of the main transcript, or of the subagent transcript at
    # path, after cursor, "next_cursor"}. With search, the steps hold only
    # those whose text has it, with any case, and with no path they come
    # from all the Agent session's transcripts. Raises NotFound for an
    # Agent session or a path that the Project does not have, else as
    # transactions! does.
    def agent_session!(project_id:, id:, path: nil, cursor: nil, from: nil, limit: nil, search: nil, order: nil, read_timeout: 10)
      body = { path: path, cursor: cursor, from: from, limit: limit, search: search, order: order }.compact
      post!("#{base_url}/api/#{project_id}/agent-sessions/#{ERB::Util.url_encode(id)}", body, read_timeout: read_timeout, open_timeout: 3)
    end

    # One raw line of an Agent session's file, for 'Show full' on a cut
    # value, as EventStore's POST /agent-sessions/:id/line answers it:
    # {"line" => the line, redacted as stored, "cut" => true when the raw
    # layer does not hold all of it}. Raises NotFound when the Project has
    # no line there, else as transactions! does.
    def agent_session_line!(project_id:, id:, path:, version:, offset:, read_timeout: 10)
      body = { path: path, version: version, offset: offset }
      post!("#{base_url}/api/#{project_id}/agent-sessions/#{ERB::Util.url_encode(id)}/line", body, read_timeout: read_timeout, open_timeout: 3)
    end

    # The Review records of an Agent Project, as EventStore's POST
    # /review-records answers them: {"review_records" => the newest record
    # of each PR, the PR stored last first, at most limit, each with its
    # place, its summary and "earlier", how many older records its PR has,
    # "more"}. Raises Unavailable as transactions! does.
    def review_records!(project_id:, limit: nil, read_timeout: 10)
      post!("#{base_url}/api/#{project_id}/review-records", { limit: limit }.compact, read_timeout: read_timeout, open_timeout: 3)
    end

    # One Review record of an Agent Project, as EventStore's POST
    # /review-records/record answers it: {"review_record" => its row, as in
    # review_records!, "record" => its JSON as text, as its block has it,
    # "rounds" => all the records of its PR, newest first}. key gives the
    # newest record of a PR (or of an Agent session id, for a record with
    # no PR), id one record. Raises NotFound when the Project has no such
    # record, else as transactions! does.
    def review_record!(project_id:, key: nil, id: nil, read_timeout: 10)
      body = { key: key, id: id }.compact
      post!("#{base_url}/api/#{project_id}/review-records/record", body, read_timeout: read_timeout, open_timeout: 3)
    end

    # The Review record of each Agent session of session_ids (at most 500)
    # that has one, as EventStore's POST /review-records/sessions answers
    # it: {"sessions" => {session id => {"id", "pr", "round"}}}, the
    # record that the server stored last of the session's own. Raises
    # Unavailable as transactions! does.
    def session_review_records!(project_id:, session_ids:, read_timeout: 10)
      post!("#{base_url}/api/#{project_id}/review-records/sessions", { session_ids: session_ids }, read_timeout: read_timeout, open_timeout: 3)
    end

    # The Runs of an Agent Project with a run event in [from, to], as
    # EventStore's POST /runs answers them: {"runs" => [...], "more"}, each
    # Run as its last event shows it, Active Runs first. project (a Project
    # slug) and state select on that last event; nil selects all. With
    # waiting_reports, a Run that waits on a person for its last report has
    # that report's "summary" and "question", each when the agent gave it and
    # cut to 1,000 characters; when only the read of those fails, no Run has
    # them and the answer has "reports_missing" => true. Raises Unavailable as
    # transactions! does.
    def runs!(project_id:, from:, to:, project: nil, state: nil, limit: nil, waiting_reports: nil, read_timeout: 10)
      body = { from: utc(from), to: utc(to), project: project, state: state, limit: limit, waiting_reports: waiting_reports }.compact
      post!("#{base_url}/api/#{project_id}/runs", body, read_timeout: read_timeout, open_timeout: 3)
    end

    # One Run of an Agent Project, as EventStore's GET /runs/:run_id answers
    # it: {"run" => the Run as its last event shows it, "events" => its run
    # events, Logs in run.seq order}, or nil when the Run has no event.
    def run!(project_id:, run_id:)
      request!("#{base_url}/api/#{project_id}/runs/#{ERB::Util.url_encode(run_id)}")
    end

    # One Evidence file (a path under evidence/) of an Agent session of an
    # Agent Project: [its bytes, its media type]. Raises NotFound when the
    # Agent session has no such file, Rejected for a path that is not under
    # evidence/, and Unavailable as transactions! does.
    def agent_evidence!(project_id:, session_id:, path:, read_timeout: 10)
      url = "#{base_url}/api/#{project_id}/agent-sessions/#{ERB::Util.url_encode(session_id)}/evidence"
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

    # The bytes of the Evidence file id, from GET /evidence/:id/content with
    # range as its Range header: yields EventStore's answer while its body
    # is still to read, so that the block can stream it with read_body.
    # Raises Unavailable when EventStore cannot be reached, or when its body
    # stops before its end.
    def evidence_content(id:, range: nil, &block)
      uri = URI("#{base_url}/evidence/#{ERB::Util.url_encode(id)}/content")
      request = Net::HTTP::Get.new(uri, "Accept-Encoding" => "identity")
      request["Range"] = range if range.present?
      Net::HTTP.start(uri.host, uri.port, open_timeout: 3, read_timeout: 30, ignore_eof: false) { |http| http.request(request, &block) }
    rescue SocketError, SystemCallError, IOError, Net::OpenTimeout, Net::ReadTimeout => e
      raise Unavailable, "EventStore connection error: #{e.message}"
    end

    # One Transaction name's breakdown over [from, to), as EventStore's POST
    # /transaction answers it: its numbers, "releases", "ops", "groups",
    # "repeats" and "slowest". Raises Unavailable as transactions! does.
    def transaction!(project_id:, name:, from:, to:, environment: nil, read_timeout: 10)
      body = { name: name, from: utc(from), to: utc(to), environment: environment.to_s }
      post!("#{base_url}/api/#{project_id}/transaction", body, read_timeout: read_timeout, open_timeout: 3)
    end

    # One page of a Project's Logs that match a Query in [from, to), newest
    # first: {"logs" => [...], "next_cursor" => String | nil}, or a tabular
    # Query's {"table" => {...}}. Pass a page's next_cursor as cursor for the
    # page of older Logs. With totals, the table of a Query that ends in a
    # summarize by a time bin also has "totals": a row per group, the other
    # by columns, with its aggregates over the whole range. With
    # timeout_seconds, EventStore stops the run after that long and this
    # raises TimedOut; Console waits a little longer, so EventStore's answer
    # comes first. parameters are the values of the Dashboard filters the
    # Query names, { name => [value, ...] }; EventStore runs any it lacks as
    # All.
    #
    # EventStore sizes the read first, from its counts (budget_body). With
    # check_budget, a Query over the budget isn't run: the answer is
    # {"refusal" => {"message", "estimate", "largest_range", "top_files",
    # "narrower_query"}} instead. force runs it as written, at a lower
    # priority. estimate answers {"estimate" => {...}, "refusal" => {...} |
    # nil} without running it. A large read takes one of EventStore's few
    # heavy-read slots; with replaces_reads_of, who it is for, it stops their
    # older large read and takes its slot, rather than being refused as busy.
    # With hold_if_incomplete, as a Threshold monitor's run sends it,
    # EventStore does not run the Query while the Project's Logs are not
    # complete, and this raises Incomplete.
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

    # A Match monitor's run: the Logs of a Project's Log batches after
    # after_batch, up to the batch Log processing has stored last, that match
    # a Query: {"logs" => [...], "total", "ingest_cursor"}, at most limit
    # Logs, newest first, and total, how many matched in all. ingest_cursor
    # is the after_batch of the next run. after_batch "" reads nothing and
    # answers the ingest_cursor to start from, which arms a Monitor; it is
    # never nil. A Query that returns a table is Rejected. Raises TimedOut
    # past timeout_seconds, when the run reads nothing and the next run starts
    # from the same after_batch.
    def logs_ingested_after(project_id:, query:, after_batch:, limit: nil, timeout_seconds: nil)
      body = { query: query, after_batch: after_batch.to_s }
      body[:limit] = limit if limit
      body[:timeout_seconds] = timeout_seconds if timeout_seconds
      CallTimings.log_read("match", project_id: project_id, query: query) do
        post!("#{base_url}/api/#{project_id}/logs/query", body, read_timeout: read_timeout(timeout_seconds))
      end
    end

    # What EventStore said in an error body it answered: the message of each
    # error, joined, or the body as text.
    def error_text(body)
      return body.to_s unless body.is_a?(Hash)

      messages = Array(body["errors"]).filter_map { |error| error.is_a?(Hash) ? error["message"] : error.to_s }
      messages << body["error"] if body["error"].present?
      messages.any? ? messages.join("; ") : body.to_json
    end

    # Why EventStore couldn't read Events, from the Unavailable it raised:
    # what it said, or that it can't be reached.
    def events_unavailable_text(error)
      error.body ? error_text(error.body) : "Events can't be read now: EventStore can't be reached."
    end

    # A Query's mistakes in a refusal or a validate answer, one line each,
    # with its line and column when it has them; or what else EventStore
    # said, as one line.
    def mistakes(body)
      errors = body.is_a?(Hash) ? Array(body["errors"]).select { |error| error.is_a?(Hash) } : []
      return [ error_text(body) ] if errors.empty?

      errors.map do |error|
        error["line"] ? "line #{error['line']}, column #{error['column']}: #{error['message']}" : error["message"].to_s
      end
    end

    # Counts the Logs in [from, to) that pass a Query's filters, per bucket
    # and Level: {"bucket_seconds", "buckets" => [{"time", "count",
    # "levels"}], "count", "levels"}. levels has every Level and "none" for
    # Logs with no Level. Without bucket_seconds EventStore picks the size.
    # timeout_seconds, check_budget, force and replaces_reads_of work as in
    # query_logs: the histogram of a Query over the budget answers
    # {"refusal" => {...}}.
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

    # Checks a Query without running it: {"errors" => [...], "chips" => Hash | nil,
    # "stages" => [...]}, where stages places each stage of a Query without
    # mistakes and says whether the Builder can show it.
    def validate_logs_query(project_id:, query:)
      post!("#{base_url}/api/#{project_id}/logs/validate", { query: query })
    end

    # One of a Project's Logs, or nil. An id that isn't a Log id (LOG_ID) is
    # nil without asking EventStore. time, the Log's own time, narrows the
    # search to that hour.
    def get_log(project_id:, log_id:, time: nil)
      return unless LOG_ID.match?(log_id.to_s)

      params = time.present? ? { time: time } : {}
      request!("#{base_url}/api/#{project_id}/logs/#{log_id}", params: params)
    end

    # A Project's Fields over [from, to), for learning what a Query can read:
    # {"built_in" => [{"name", "type"}], "attributes" => [{"name", "type",
    # "logs"}], "truncated"}. built_in are the built-in fields; attributes the
    # top Attributes of the UTC days the range touches, most Logs first, at
    # most limit (EventStore's default 100, at most 500), and truncated
    # whether there were more. An Attribute's type is "string", "number" or
    # "bool", and a name whose values have two types is listed for each.
    def logs_fields(project_id:, from:, to:, limit: nil)
      params = { from: utc(from), to: utc(to) }
      params[:limit] = limit if limit
      get!("#{base_url}/api/#{project_id}/logs/fields", params)
    end

    # A Query printed as readable SQL against the logs table of a Project's
    # [from, to): {"sql" => String}. It runs nothing, but seeds SQL mode, so
    # it is refused like Run SQL while SQL queries are off.
    def readable_logs_sql(project_id:, query:, from:, to:)
      refuse_sql_unless_enabled!
      post!("#{base_url}/api/#{project_id}/logs/readable-sql", { query: query, from: utc(from), to: utc(to) }, sql: true)
    end

    # Runs SQL as written, as the Project's SQL user, whose logs and events
    # tables show the Project's rows of [from, to):
    # {"table" => {"columns", "rows", "truncated"}}, shaped like a tabular
    # Query's run. Raises SQLQueriesOff while SQL queries are off.
    # timeout_seconds and hold_if_incomplete work as in query_logs.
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

    # Compiles a Log transform's program without running it: {"errors" =>
    # [...], "warnings" => [...]}, each {"message", "code", "start", "end",
    # "text"}, where start and end are byte offsets in the program and text
    # is VRL's formatted diagnostic. A program over 64 KB is an error.
    def check_log_transform(project_id:, program:)
      post!("#{base_url}/api/#{project_id}/logs/transform/check", { program: program })
    end

    # Checks extra Redaction patterns before they save: {"errors" => [{"index",
    # "pattern", "error"}]}, with index from 0, and no error when each can be
    # saved. A pattern must be a valid Go regular expression that can't match
    # a quote or a backslash; at most 100 patterns.
    def check_redaction_patterns(patterns:)
      post!("#{base_url}/redaction-patterns/check", { patterns: patterns })
    end

    # Runs a draft program on the Project's recent arrivals, or on up to 200
    # logs given as JSON objects, storing nothing: {"results" => [{"before",
    # "after"} | {"before", "dropped" => true} | {"before", "error"}], "kept",
    # "dropped", "failed"}, before and after shaped as query_logs' Logs. A
    # draft that doesn't compile answers the check's "errors" instead.
    def preview_log_transform(project_id:, program:, logs: nil)
      body = { program: program }
      body[:logs] = logs if logs
      post!("#{base_url}/api/#{project_id}/logs/transform/preview", body)
    end

    # The running counts of the Project's current Log transform since
    # EventStore started or the version changed: {"version_id", "processed",
    # "dropped", "failed", "average_micros"}, with "compile_error" when the
    # version doesn't compile.
    def log_transform_stats(project_id:)
      get!("#{base_url}/api/#{project_id}/logs/transform/stats", {})
    end

    # Sends Logs to a Project's ingest as a shipper would, with one of its
    # keys: {"accepted", "dropped", "truncated"}. A 200 means they are stored;
    # Log processing makes them readable a moment later.
    def ingest_logs(project_id:, key:, logs:)
      post!("#{ingest_url}/api/#{project_id}/logs", logs, headers: { authorization: "Bearer #{key}" }, read_timeout: 10)
    end

    private

    # The answer of a run, or Incomplete when EventStore held it.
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

    # A run's fields that say how EventStore sizes its read, and whose older
    # large read it replaces, only those set. A run without check_budget, as
    # a Dashboard's Chart or a Monitor's, is never refused: EventStore only
    # logs its estimate.
    def budget_body(check_budget: false, force: false, estimate: false, replaces_reads_of: nil)
      { check_budget: check_budget, force: force, estimate: estimate, replaces_reads_of: replaces_reads_of }.select { |_, value| value }
    end

    # How long Console waits for a run given timeout_seconds: a little
    # longer, so EventStore's 504 comes first. nil, no limit, without one.
    def read_timeout(timeout_seconds)
      timeout_seconds && (timeout_seconds + TIMEOUT_GRACE_SECONDS)
    end

    # Pass read_timeout: nil for a run with no timeout_seconds, which waits as
    # long as its Query takes. Opening the connection still times out.
    # Pass sql: true for a SQL endpoint, whose 403 means SQL queries are off.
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

    # A Log call's GET, with params as its query string, answered as post!
    # answers.
    def get!(url, params)
      execute!(method: :get, url: url, headers: { accept: :json, params: params })
    end

    # Sends a Log call's request and parses EventStore's JSON answer. A 400
    # raises Rejected, a 504 TimedOut, and a 403 SQLQueriesOff when sql.
    # Anything else, a timeout included, raises Unavailable.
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

    # Why a call gave up waiting on EventStore: connecting or reading, and
    # after how long when the request set a limit.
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

  # ============================================================================
  # Instance Methods - Query Builder
  # ============================================================================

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

  # Chainable methods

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

  # Like all, but raises Unavailable instead of answering [] when EventStore
  # cannot answer, so a page can say Events can't be read rather than show
  # none.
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

  # Like count, but raises Unavailable instead of counting 0 when EventStore
  # cannot answer.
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

  # Returns { event:, prev_uuid:, next_uuid: } in a single API call
  # If uuid_filter is set, fetches that event; otherwise fetches the latest event
  def get_event_with_context
    get_event_with_context!
  rescue Unavailable => e
    Rails.logger.error(e.message)
    nil
  end

  # Like get_event_with_context, but raises Unavailable instead of answering
  # nil when EventStore cannot answer.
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
