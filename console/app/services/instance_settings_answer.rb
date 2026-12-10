# frozen_string_literal: true

class InstanceSettingsAnswer
  SIGN_UP_COMMAND = "bin/rails instance_settings:set SIGN_UP_OPEN=true|false"

  def initialize(settings = InstanceSetting.current, request_url:, env: ENV)
    @settings = settings
    @request_url = request_url
    @env = env
  end

  def as_json(*)
    {
      editable: {
        sql_queries_enabled: @settings.sql_queries_enabled,
        sql_queries_description: InstanceSetting::SQL_QUERIES_DESCRIPTION,
        default_log_retention_days: @settings.default_log_retention_days,
        default_trace_retention_days: @settings.default_trace_retention_days,
        log_all_reads: @settings.log_all_reads,
        log_mcp_reads: @settings.log_mcp_reads,
        send_console_issues: @settings.send_console_issues,
        trace_console: @settings.trace_console,
        logs_text_match_budget_mb: @settings.logs_text_match_budget_mb,
        logs_read_threads: @settings.logs_read_threads,
        local_cache_hours: @settings.local_cache_hours,
        console_url: @settings.console_url,
        console_url_fallback: PublicUrls.console_url_fallback(@request_url, env: @env),
        ingest_url: @settings.ingest_url,
        ingest_url_fallback: PublicUrls.ingest_url_fallback(@request_url, settings: @settings, env: @env),
        dispatcher_url: @settings.dispatcher_url,
        dispatcher_webhook_url: @settings.dispatcher_webhook_url,
        redaction_patterns: @settings.redaction_patterns,
        redaction_defaults: InstanceSetting::REDACTION_DEFAULTS,
      },
      sign_up: {
        open: @settings.sign_up_open,
        command: SIGN_UP_COMMAND,
      },
      passkeys: PasskeyOffer.current(settings: @settings, env: @env).as_json,
      restart_to_change: [
        { name: "Console", settings: ConsoleEnvironment.new(env: @env).settings },
        event_store_group
      ],
    }
  end

  private

  def event_store_group
    { name: "EventStore", settings: EventStoreConfig.new(EventStore.config).settings }
  rescue EventStore::Unavailable => e
    { name: "EventStore", unavailable: "Couldn't read EventStore's config: #{e.message}" }
  end
end
