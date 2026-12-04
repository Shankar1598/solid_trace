# frozen_string_literal: true

module CallTimings
  class Context < ActiveSupport::CurrentAttributes
    attribute :origin, :request_id, :user, :instance_settings

    def log_all_reads?
      read_instance_settings.log_all_reads?
    end

    def log_mcp_reads?
      read_instance_settings.log_mcp_reads?
    end

    private

    def read_instance_settings
      self.instance_settings ||= InstanceSetting.current
    end
  end

  OUTCOMES = {
    "EventStore::Rejected" => "rejected",
    "EventStore::TimedOut" => "timed_out",
    "EventStore::Unavailable" => "unavailable",
    "EventStore::SQLQueriesOff" => "sql_off",
  }.freeze

  class << self
    def mcp_tool(tool, arguments, user)
      started = now
      arguments = ActiveSupport::ParameterFilter.new(Rails.application.config.filter_parameters).filter(arguments)
      response = Context.set(origin: "mcp:#{tool}", user: user) { yield }
      error = response.error? ? response.content.filter_map { |part| part[:text] }.join("\n") : nil
      write("mcp_tool", "MCP tool #{tool}", started, error ? "error" : "ok", error,
        user: user, tool: tool, arguments: arguments)
      response
    rescue StandardError => e
      write("mcp_tool", "MCP tool #{tool}", started, "exception", "#{e.class}: #{e.message}",
        user: user, tool: tool, arguments: arguments)
      raise
    end

    def log_read(read, project_id:, query:, from: nil, to: nil)
      return yield unless logged_read?

      started = now
      fields = { read: read, origin: Context.origin, project_id: project_id, query: query, from: from&.utc&.iso8601(3), to: to&.utc&.iso8601(3) }
      answer = yield
      write("log_read", "Log read #{read}", started, "ok", nil, **fields, rows: rows(answer))
      answer
    rescue StandardError => e
      outcome = e.class.ancestors.lazy.filter_map { |kind| OUTCOMES[kind.name] }.first || "exception"
      write("log_read", "Log read #{read}", started, outcome, e.message, **fields)
      raise
    end

    def logged_read?
      Context.log_all_reads? || (Context.origin.to_s.start_with?("mcp:") && Context.log_mcp_reads?)
    end

    def user
      Context.user || Current.user
    end

    private

    def now
      Process.clock_gettime(Process::CLOCK_MONOTONIC)
    end

    def rows(answer)
      return unless answer.is_a?(Hash)

      (answer["logs"] || answer.dig("table", "rows") || answer["buckets"])&.size
    end

    def write(kind, message, started, outcome, error, user: self.user, **fields)
      output = Rails.configuration.x.call_timings_output
      return unless output

      duration_ms = ((now - started) * 1000).round(1)
      line = {
        time: Time.current.utc.iso8601(3),
        level: outcome == "ok" ? "info" : "warn",
        message: "#{message}, #{duration_ms} ms",
        kind: kind,
        duration_ms: duration_ms,
        outcome: outcome,
        error: error,
        user_id: user&.id,
        user_email: user&.email,
        user_name: user&.name,
        request_id: Context.request_id,
        version: Rails.configuration.x.solidtrace_version,
        **fields,
      }.compact
      output.write("#{JSON.generate(line)}\n")
    rescue StandardError => e
      Rails.logger.warn("Call timing not written: #{e.class}: #{e.message}")
    end
  end
end
