# frozen_string_literal: true

Sentry.init do |config|
  config.dsn = ENV["SENTRY_DSN"].presence || Rails.application.credentials[:sentry_dsn]
  # The sampler is set only with a rate, as any sampler turns tracing on.
  rate = Float(ENV["SENTRY_TRACES_SAMPLE_RATE"].presence, exception: false)
  if rate
    config.traces_sample_rate = rate
    config.traces_sampler = ->(context) { ConsoleSentry.traces_sample_rate(context, rate) }
  end
  config.before_send = ->(event, hint) { ConsoleSentry.before_send(event, hint) }
  config.breadcrumbs_logger = [ :active_support_logger, :http_logger ]
  commit = begin
    `git rev-parse HEAD 2>/dev/null`.strip
  rescue Errno::ENOENT
    nil
  end
  config.release = commit.presence || ENV["SOLIDTRACE_VERSION"]
end
