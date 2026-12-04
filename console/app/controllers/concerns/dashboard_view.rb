# frozen_string_literal: true

module DashboardView
  extend ActiveSupport::Concern

  private

  def dashboard_page(dashboard)
    shown = params.permit(:range, :from, :to).to_h.merge(Dashboard.filter_link_params(shown_filter_values))
    path = dashboard_path(dashboard, org_slug: @current_org.slug)
    shown.empty? ? path : "#{path}?#{Rack::Utils.build_query(shown)}"
  end

  def shown_filter_values
    Dashboard.filter_values_in(request.query_string)
  end
end
