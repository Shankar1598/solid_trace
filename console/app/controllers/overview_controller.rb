# frozen_string_literal: true

class OverviewController < ApplicationController
  layout "dashboard"

  before_action :set_current_org

  def show
    overview = Overview.new(organization: @current_org, user: current_user, range: params[:range])
    render inertia: "Overview/Show", props: { overview: overview.to_h }
  end
end
