# frozen_string_literal: true

module ChartRunning
  extend ActiveSupport::Concern

  included do
    include EventStoreProxy

    rescue_from ChartRuns::Busy, with: :chart_runs_busy
    rescue_from ChartRuns::NotATable, with: :not_a_table
  end

  private

  def run_chart(project, query, parameters: nil, language: "query")
    render json: ChartRuns.run_chart(project, query, from: @from, to: @to, parameters: parameters, language: language)
  end

  def not_a_table(error)
    render json: { error: error.message }, status: :unprocessable_content
  end

  def chart_runs_busy
    render json: { error: "Console is busy running other charts. Refresh in a moment." }, status: :service_unavailable
  end
end
