# frozen_string_literal: true

class ConsoleEnvironment
  DEFAULT_WEB_THREADS = 10
  DEFAULT_JOB_PROCESSES = "1"

  SECRETS = { "SECRET_KEY_BASE" => "Secret key base", "SENTRY_DSN" => "Sentry DSN" }.freeze

  def initialize(env: ENV)
    @env = env
  end

  def settings
    [
      row("HTTPS", "CONSOLE_URL", PublicUrls.https? ? "On" : "Off"),
      row("EventStore query API", "EVENT_STORE_URL", EventStore.base_url),
      row("EventStore ingest", "EVENT_STORE_INGEST_URL", EventStore.ingest_url),
      row("Version", "SOLIDTRACE_VERSION", Rails.application.config.x.solidtrace_version),
      row("Web threads", "RAILS_MAX_THREADS", web_threads.to_s),
      row("Job processes", "JOB_CONCURRENCY", @env.fetch("JOB_CONCURRENCY", DEFAULT_JOB_PROCESSES)),
      row("Log level", "RAILS_LOG_LEVEL", Rails.application.config.log_level.to_s),
      row("Traces sample rate", "SENTRY_TRACES_SAMPLE_RATE", @env["SENTRY_TRACES_SAMPLE_RATE"].presence),
      *SECRETS.map { |source, label| secret_row(label, source) },
    ]
  end

  private

  def row(label, source, value)
    { label: label, source: source, value: value, default: @env[source].blank?, secret: false }
  end

  def secret_row(label, source)
    { label: label, source: source, value: @env[source].present?, default: @env[source].blank?, secret: true }
  end

  def web_threads
    (defined?(Puma::Server) && Puma::Server.current&.max_threads) || @env.fetch("RAILS_MAX_THREADS", DEFAULT_WEB_THREADS).to_i
  end
end
