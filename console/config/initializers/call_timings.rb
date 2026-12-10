# frozen_string_literal: true

Rails.application.config.x.solidtrace_version = ENV.fetch("SOLIDTRACE_VERSION", "dev")

Rails.application.config.x.call_timings_output =
  case Rails.env
  when "production" then $stdout.tap { |io| io.sync = true }
  when "development" then File.open(Rails.root.join("log/call_timings.log"), "a").tap { |io| io.sync = true }
  end
