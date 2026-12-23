# frozen_string_literal: true

class FleetController < ApplicationController
  layout "dashboard"

  before_action :set_current_org

  def index
    props = FleetView.new(user: current_user, organization: @current_org).to_h.merge(settings_path: agent_session_settings_path(org_slug: @current_org.slug))
    props[:can_turn_on] = @current_org.admin?(current_user) unless props[:on]
    render inertia: "Fleet/Index", props: { fleet: props }
  end
end
