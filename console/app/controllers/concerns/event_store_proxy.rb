# frozen_string_literal: true

module EventStoreProxy
  extend ActiveSupport::Concern

  # How long a run for the browser may take before EventStore stops it: the
  # explorer's runs, a Dashboard's charts and a Monitor's preview. Thruster's
  # HTTP_WRITE_TIMEOUT (deploy/docker-compose.yml) must stay well above it, or
  # a timed-out run's answer is cut off.
  RUN_TIMEOUT_SECONDS = 30

  SQL_TIMEOUT_SECONDS = RUN_TIMEOUT_SECONDS

  included do
    rescue_from EventStore::SQLQueriesOff, with: :sql_queries_off
    rescue_from EventStore::Rejected, with: :eventstore_rejected
    rescue_from EventStore::Unavailable, with: :eventstore_unavailable
    rescue_from EventStore::TimedOut, with: :run_timed_out
  end

  private

  def run_timed_out(error)
    message = error.body.is_a?(Hash) ? EventStore.error_text(error.body) : "the run was stopped at its timeout: try a shorter time range"
    render json: { error: message }, status: :gateway_timeout
  end

  def sql_queries_off(error)
    render json: { error: error.message }, status: :forbidden
  end

  def eventstore_rejected(error)
    render json: error.body, status: :bad_request
  end

  def eventstore_unavailable(error)
    Rails.logger.error(error.message)
    render json: { error: "EventStore is unavailable. Try again shortly." }, status: :bad_gateway
  end

  def set_time_range
    @from, @to = [ params[:from], params[:to] ].map do |value|
      Time.iso8601(value.to_s)
    rescue ArgumentError
      nil
    end
    render json: { error: "from and to must be ISO 8601 times" }, status: :bad_request unless @from && @to
  end
end
