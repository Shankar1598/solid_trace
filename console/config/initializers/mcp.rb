# frozen_string_literal: true

MCP.configure do |config|
  config.exception_reporter = lambda do |error, _context|
    next if error.is_a?(MCP::Server::RequestHandlerError) && error.error_type != :internal_error

    backtrace = Rails.backtrace_cleaner.clean(error.backtrace.to_a)
    Rails.logger.error([ "MCP: #{error.class}: #{error.message}", *backtrace ].join("\n"))
    Sentry.capture_exception(error)
  end
end
