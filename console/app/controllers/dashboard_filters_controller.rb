# frozen_string_literal: true

class DashboardFiltersController < ApplicationController
  include ChartRunning

  before_action :set_current_org
  before_action :set_time_range, only: :values

  def values
    dashboard = @current_org.dashboards.find(params[:dashboard_id])
    project_id, field = dashboard.field_select(params[:name])
    raise ActiveRecord::RecordNotFound unless field

    project = @current_org.projects.find(project_id)
    render json: { values: ChartRuns.field_values(project, field, from: @from, to: @to) }
  end
end
