# frozen_string_literal: true

class AgentSessionSettingsController < ApplicationController
  layout "dashboard"

  before_action :set_current_org
  before_action :require_admin, only: [ :create, :update ]
  before_action :require_agent_project, only: [ :update ]

  def show
    render inertia: "Settings/AgentSessions", props: page_props
  end

  def create
    answer AgentSessionsSettings.turn_on(organization: @current_org, user: current_user, entries: entries, confirmed: params[:confirmed]),
      "Agent sessions turned on"
  end

  def update
    answer AgentSessionsSettings.save(project: @current_org.agent_project, user: current_user, entries: entries,
      confirmed: params[:confirmed]), "Captured repositories saved"
  end

  private

  # A refused write shows the page again with its errors: rendered, not
  # redirected, as the errors of many entries overflow the session's cookie.
  def answer(result, notice)
    if result.done?
      redirect_to page_path, notice: notice
    else
      render inertia: "Settings/AgentSessions", props: page_props.merge(errors: result.errors)
    end
  end

  # The entries as the form sends them: an array, where [""] is an empty
  # list, as a form can't send an empty array.
  def entries
    Array(params[:captured_repositories]).map(&:to_s).reject(&:blank?)
  end

  def require_admin
    head :forbidden unless admin?
  end

  def require_agent_project
    redirect_to(page_path, alert: "Turn on Agent sessions first.") unless @current_org.agent_project
  end

  def admin?
    @current_org.admin?(current_user)
  end

  def page_path
    agent_session_settings_path(org_slug: @current_org.slug)
  end

  def page_props
    project = @current_org.agent_project
    {
      agent_sessions: {
        on: project.present?,
        project: project && ProjectSerializer.new(project).as_json,
        captured_repositories: project&.captured_repositories || [],
        pr_states_problem: project && AgentSessionsSettings.pr_states_problem(project),
      },
      more_settings: MoreSettings.for(:agent_sessions, user: current_user, organization: @current_org),
      notice_text: AgentSessionsSettings::NOTICE,
      can_manage: admin?,
    }
  end
end
