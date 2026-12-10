# frozen_string_literal: true

class InstanceSettingsController < ApplicationController
  layout "dashboard"
  before_action :set_current_org
  before_action :require_instance_admin, only: :show
  before_action -> { head :forbidden unless current_user.instance_admin? }, only: :update

  def show
    settings = InstanceSetting.current
    render inertia: "Settings/Instance", props: {
      settings: InstanceSettingsAnswer.new(settings, request_url: request.base_url).as_json,
      dispatcher: Dispatcher.on?(settings: settings) ? InertiaRails.defer { dispatcher_status(settings) } : nil,
    }
  end

  def update
    settings = InstanceSetting.current
    changes = params.fetch(:instance_settings, {})
      .permit(*(InstanceSetting::EDITABLE - [ :redaction_patterns ]), redaction_patterns: [])
    if settings.update_editable(changes,
        confirm_passkeys_stop_working: params[:confirm_passkeys_stop_working].to_s == "true")
      redirect_to instance_settings_path(org_slug: @current_org.slug), notice: "Instance settings saved"
    else
      errors = settings.errors.to_hash
      errors[:passkeys_stop_working] = errors.delete(:base) if settings.errors.of_kind?(:base, :passkeys_stop_working)
      redirect_to instance_settings_path(org_slug: @current_org.slug), inertia: { errors: errors }
    end
  end

  private

  def dispatcher_status(settings)
    status = Dispatcher.new(user: current_user, organization: @current_org, settings: settings).status
    solidtrace = status["solidtrace"].is_a?(Hash) ? status["solidtrace"] : {}
    { version: status["version"].presence, token_active: solidtrace["token_active"] == true,
      token_error: solidtrace["error"].presence }.compact
  rescue Dispatcher::Unavailable, Dispatcher::Refused => e
    { error: e.message }
  end
end
