# frozen_string_literal: true

class FactoryRoutesController < ApplicationController
  before_action :set_current_org
  before_action :set_project

  FORM_ERRORS = [ 400, 409, 422 ].freeze

  def create
    change("Route added") { |factory| factory.add_route(route[:connection], route[:match]) }
  end

  def destroy
    change("Route removed") { |factory| factory.remove_route(route[:connection], route[:match]) }
  end

  private

  def set_project
    raise ActiveRecord::RecordNotFound unless Dispatcher.on?(@current_org)

    @project = @current_org.projects.find_by!(slug: params[:project_slug])
    head :forbidden unless policy(@project).update?
  end

  def route
    params.fetch(:route, {}).permit(:connection, :match)
  end

  def change(notice)
    back = project_path(@project, org_slug: @current_org.slug)
    yield FactorySettings.new(user: current_user, project: @project)
    redirect_to back, notice: notice
  rescue FactorySettings::NoSettings => e
    redirect_to back, inertia: { errors: { factory_routes: e.message } }
  rescue Dispatcher::Refused, Dispatcher::Unavailable => e
    if e.is_a?(Dispatcher::Refused) && FORM_ERRORS.include?(e.status)
      redirect_to back, inertia: { errors: { factory_routes: FactorySettings.message(e) } }
    else
      redirect_to back, alert: "The Dispatcher did not save the routes: #{e.message}"
    end
  end
end
