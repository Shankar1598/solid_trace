# frozen_string_literal: true

class FactorySettingsController < ApplicationController
  before_action :set_current_org

  FORM_ERRORS = [ 400, 422 ].freeze

  def update
    raise ActiveRecord::RecordNotFound unless Dispatcher.on?(@current_org)

    project = @current_org.projects.find_by!(slug: params[:project_slug])
    return head :forbidden unless policy(project).update?

    back = project_path(project, org_slug: @current_org.slug)
    FactorySettings.new(user: current_user, project: project)
      .save(params.fetch(:factory, {}).permit(*FactorySettings::FIELDS, :task_list, :pr_gate).to_h)
    FactoryDashboard.make_once(organization: @current_org, user: current_user)
    redirect_to back, notice: "Factory settings saved"
  rescue Dispatcher::Refused, Dispatcher::Unavailable => e
    if e.is_a?(Dispatcher::Refused) && FORM_ERRORS.include?(e.status)
      redirect_to back, inertia: { errors: { factory: FactorySettings.message(e) } }
    else
      redirect_to back, alert: "The Dispatcher did not save the Factory settings: #{e.message}"
    end
  end
end
