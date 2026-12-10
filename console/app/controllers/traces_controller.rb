# frozen_string_literal: true

class TracesController < ApplicationController
  layout "dashboard"

  before_action :set_current_org

  def show
    trace = TraceView.new(organization: @current_org, trace_id: params[:trace_id], time: hint)
    render inertia: "Traces/Show", props: { trace: trace.to_h }
  end

  private

  def hint
    Time.iso8601(params[:time].to_s) if params[:time].present?
  rescue ArgumentError
    nil
  end
end
