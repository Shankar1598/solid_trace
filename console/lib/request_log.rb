# frozen_string_literal: true

require "active_support"
require "active_support/logger"
require "lograge"

module RequestLog
  ROUTE_PARAMS = %w[controller action format].freeze

  class << self
    def configure(lograge)
      lograge.enabled = true
      lograge.base_controller_class = %w[ActionController::Base ActionController::API]
      lograge.logger = ActiveSupport::Logger.new($stdout)
      lograge.formatter = Lograge::Formatters::Json.new
      # Rails silences /up, but not in lograge's logger.
      lograge.ignore_actions = [ "Rails::HealthController#show" ]
      lograge.custom_payload { |controller| user(controller.try(:current_user)) }
      lograge.custom_options = method(:request)
      lograge.before_format = method(:line)
    end

    def user(user)
      { user_id: user&.id, user_email: user&.email, user_name: user&.name }
    end

    def request(event)
      request = event.payload[:request]
      params = event.payload[:params].except(*ROUTE_PARAMS)
      {
        request_id: request.request_id,
        remote_ip: request.remote_ip,
        user_agent: request.user_agent,
        params: params.presence&.to_json,
        version: Rails.configuration.x.solidtrace_version,
        trace_id: Sentry.get_current_scope&.get_span&.trace_id,
      }
    end

    def line(data, _payload)
      duration_ms = data[:duration]&.round(1)
      dropped = [ :duration, :view, :db, :allocations ]
      dropped << :location if data[:controller].to_s.start_with?("Oauth::")
      {
        time: Time.current.utc.iso8601(3),
        level: data[:status].to_i >= 500 ? "error" : "info",
        message: "#{data[:method]} #{data[:path]} #{data[:status]}, #{duration_ms} ms",
        kind: "request",
        **data.except(*dropped),
        duration_ms: duration_ms,
        view_ms: data[:view]&.round(1),
        db_ms: data[:db]&.round(1),
      }.compact
    end
  end
end
