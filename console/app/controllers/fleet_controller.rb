# frozen_string_literal: true

# The Fleet page (Coding agents navigation): what each agent of the
# Organization works on now. FleetView builds it. Each member sees it;
# someone outside the Organization gets 404 (set_current_org). With Agent
# sessions off, the page tells how to turn them on.
class FleetController < ApplicationController
  layout "dashboard"

  before_action :set_current_org

  def index
    props = FleetView.new(organization: @current_org).to_h.merge(settings_path: agent_session_settings_path(org_slug: @current_org.slug))
    props[:can_turn_on] = admin? unless props[:on]
    render inertia: "Fleet/Index", props: { fleet: props }
  end

  private

  def admin?
    @current_org.organization_users.find_by(user: current_user)&.admin? || false
  end
end
