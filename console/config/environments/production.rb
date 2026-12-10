# frozen_string_literal: true

require "active_support/core_ext/integer/time"
require_relative "../../lib/level_log_formatter"
require_relative "../../lib/request_log"

Rails.application.configure do
  config.enable_reloading = false

  config.eager_load = true

  config.consider_all_requests_local = false

  config.action_controller.perform_caching = true

  config.public_file_server.headers = { "cache-control" => "public, max-age=#{1.year.to_i}" }

  config.active_storage.service = :local

  console_url = URI(ENV["CONSOLE_URL"].presence || "http://example.com")
  if console_url.scheme == "https"
    config.assume_ssl = true
    # Secure cookies and the http-to-https redirect. HSTS stays off until the
    # install has a domain: browsers ignore it for an IP, and on a test hostname
    # it would refuse plain HTTP for years after HTTPS was turned off.
    config.force_ssl = true
    config.ssl_options = { hsts: false, redirect: { exclude: ->(request) { request.path == "/up" } } }
  end

  # There are no log tags: lograge's patch of
  # Rails::Rack::Logger pushes them but never pops them.
  config.logger = LevelLogFormatter.logger(STDOUT)
  RequestLog.configure(config.lograge)

  config.log_level = ENV.fetch("RAILS_LOG_LEVEL", "info")

  config.silence_healthcheck_path = "/up"

  config.active_support.report_deprecations = false

  config.cache_store = :solid_cache_store

  config.active_job.queue_adapter = :solid_queue
  config.solid_queue.connects_to = { database: { writing: :queue } }

  config.action_mailer.default_url_options = { host: "localhost", port: 3000 }

  config.i18n.fallbacks = true

  config.active_record.dump_schema_after_migration = false

  config.active_record.attributes_for_inspect = [ :id ]
end
