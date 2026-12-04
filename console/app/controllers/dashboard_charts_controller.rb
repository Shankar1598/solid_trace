# frozen_string_literal: true

class DashboardChartsController < ApplicationController
  include ChartRunning
  include DashboardView

  before_action :set_current_org
  before_action :set_dashboard
  before_action :set_chart, only: %i[update destroy duplicate data]
  before_action :set_time_range, only: %i[data preview]

  def create
    chart = @dashboard.charts.new(chart_params)
    if !chart_params.key?(:x) && !chart_params.key?(:y)
      chart.x, chart.y = @dashboard.place(chart.section_id, chart.w)
    elsif !chart_params.key?(:y)
      chart.y = @dashboard.bottom(chart.section_id)
    end
    save(chart, notice: "Chart added.", status: :created)
  end

  def update
    @chart.assign_attributes(chart_params)
    @chart.y = @dashboard.bottom(@chart.section_id) if @chart.section_id_changed? && !chart_params.key?(:y)
    save(@chart, notice: "Chart saved.")
  end

  def destroy
    @chart.destroy
    respond_to do |format|
      format.html { redirect_to dashboard_page(@dashboard), notice: "Chart deleted." }
      format.json { head :no_content }
    end
  end

  def duplicate
    copy = @chart.dup
    x, y = @dashboard.place(@chart.section_id, @chart.w)
    copy.assign_attributes(title: @chart.title.blank? ? @chart.title : "#{@chart.title} (copy)".truncate(200), x: x, y: y)
    save(copy, notice: "Chart duplicated.", status: :created)
  end

  def data
    return render json: { error: "A Text block runs no Query." }, status: :unprocessable_content if @chart.text?

    run_chart(@current_org.projects.find(@chart.project_id), @chart.query,
              parameters: @dashboard.filter_values(shown_filter_values), language: @chart.language)
  end

  def preview
    given = params[:parameters].respond_to?(:to_unsafe_h) ? params[:parameters].to_unsafe_h : {}
    language = params[:language] == "sql" ? "sql" : "query"
    run_chart(@current_org.projects.find(params[:project_id]), params[:query].to_s,
              parameters: @dashboard.filter_values(given), language: language)
  end

  private

  def set_dashboard
    @dashboard = @current_org.dashboards.find(params[:dashboard_id])
  end

  def set_chart
    @chart = @dashboard.charts.find(params[:id])
  end

  def chart_params
    @chart_params ||= begin
      permitted = params.require(:chart).permit(:project_id, :section_id, :title, :query, :language, :text, :viz, :x, :y, :w, :h, options: [ :stacked, :unit, :decimals, { thresholds: %i[value label severity] } ])
      %i[section_id query text].each { |key| permitted[key] = permitted[key].presence if permitted.key?(key) }
      permitted[:project] = @current_org.projects.find_by(id: permitted.delete(:project_id)) if permitted.key?(:project_id)
      permitted
    end
  end

  def save(chart, notice:, status: :ok)
    respond_to do |format|
      if chart.save
        format.html { redirect_to dashboard_page(@dashboard), notice: notice }
        format.json { render json: DashboardChartSerializer.new(chart).as_json, status: status }
      else
        format.html { redirect_to dashboard_page(@dashboard), inertia: { errors: chart.errors.to_hash } }
        format.json { render json: { errors: chart.errors.to_hash }, status: :unprocessable_content }
      end
    end
  end
end
