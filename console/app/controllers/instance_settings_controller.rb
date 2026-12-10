# frozen_string_literal: true

class InstanceSettingsController < ApplicationController
  layout "dashboard"
  before_action :set_current_org
  before_action :require_instance_admin, only: :show
  before_action -> { head :forbidden unless current_user.instance_admin? }, only: [ :update, :dispatchers ]

  def show
    settings = InstanceSetting.current
    with_url = Organization.where.not(dispatcher_url: nil).order(:slug).to_a
    render inertia: "Settings/Instance", props: {
      settings: InstanceSettingsAnswer.new(settings, request_url: request.base_url).as_json,
      dispatchers: with_url.any? ? InertiaRails.defer { dispatcher_statuses(with_url) } : nil,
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

  def dispatchers
    rows = params.permit(organizations: [ :slug, :dispatcher_url, :dispatcher_webhook_url ]).fetch(:organizations, [])
    organizations, problems = Organization.assign_dispatcher_urls(rows)
    if problems.empty?
      Organization.transaction { organizations.each(&:save!) }
      redirect_to instance_settings_path(org_slug: @current_org.slug), notice: "Dispatcher URLs saved"
    else
      redirect_to instance_settings_path(org_slug: @current_org.slug), inertia: { errors: problems.transform_values(&:first) }
    end
  end

  private

  def dispatcher_statuses(organizations)
    by_url = organizations.group_by(&:dispatcher_url).transform_values { |same| dispatcher_status(same.first) }
    organizations.to_h { |organization| [ organization.slug, by_url.fetch(organization.dispatcher_url) ] }
  end

  def dispatcher_status(organization)
    status = Dispatcher.new(user: current_user, organization: organization).status
    solidtrace = status["solidtrace"].is_a?(Hash) ? status["solidtrace"] : {}
    { version: status["version"].presence, token_active: solidtrace["token_active"] == true,
      token_error: solidtrace["error"].presence }.compact
  rescue Dispatcher::Unavailable, Dispatcher::Refused => e
    { error: e.message }
  end
end
