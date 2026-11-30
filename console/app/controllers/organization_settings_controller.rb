# frozen_string_literal: true

# The Organization's settings page: its name and slug, its Monitor status
# Integration, which only an admin chooses, and Require two-factor, which only
# an admin who has Two-factor turns on or off. No MCP tool reads or changes
# Require two-factor, so a leaked API token can't. The MCP tools
# list_integrations and set_monitor_status_integration read and choose the
# Monitor status Integration, for an admin too.
class OrganizationSettingsController < ApplicationController
  layout "dashboard"
  before_action :set_current_org

  def show
    render inertia: "Settings/Organization", props: {
      organization: OrganizationSerializer.new(@current_org, include_members: true).as_json,
      tab: params[:tab] || "general",
      require_two_factor: {
        on: @current_org.require_two_factor,
        can_change: @current_org.can_require_two_factor?(current_user),
        you_have_two_factor: current_user.two_factor?,
        members_without_two_factor: @current_org.members_without_two_factor,
      },
      monitor_status: {
        integration_id: @current_org.monitor_status_integration_id,
        can_change: @current_org.admin?(current_user),
        options: IntegrationOptionSerializer.list(@current_org.monitor_status_integration_options),
        after_minutes: IntegrationNotification::NOT_RUNNING_AFTER.in_minutes.to_i,
      },
    }
  end

  def update
    if organization_params.key?(:require_two_factor) && !@current_org.can_require_two_factor?(current_user)
      redirect_to organization_path(org_slug: @current_org.slug),
        alert: "Only an admin who has Two-factor can change Require two-factor."
    elsif organization_params.key?(:monitor_status_integration_id) && !@current_org.admin?(current_user)
      redirect_to organization_path(org_slug: @current_org.slug),
        alert: "Only an admin can choose the Monitor status Integration."
    elsif @current_org.update(organization_params)
      redirect_to organization_path(org_slug: @current_org.slug), notice: "Organization settings updated"
    else
      redirect_to organization_path(org_slug: @current_org.slug), inertia: { errors: @current_org.errors.to_hash }
    end
  end

  private

  def organization_params
    params.require(:organization).permit(:name, :slug, :require_two_factor, :monitor_status_integration_id)
  end
end
