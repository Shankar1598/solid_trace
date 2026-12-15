# frozen_string_literal: true

class AgentSessionSettingsController < ApplicationController
  layout "dashboard"

  before_action :set_current_org
  before_action :require_admin, only: [ :create, :update, :task_lists, :artifact_retention, :forge_token, :remove_forge_token ]
  before_action :require_agent_project, only: [ :update, :task_lists, :artifact_retention, :forge_token, :remove_forge_token ]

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

  def task_lists
    answer AgentSessionsSettings.save_task_lists(project: @current_org.agent_project,
      entries: entries(:task_list_repositories)), "Task lists saved"
  end

  def artifact_retention
    answer AgentSessionsSettings.save_artifact_retention(project: @current_org.agent_project, days: params[:artifact_retention_days]),
      "Artifact Retention saved"
  end

  def forge_token
    answer AgentSessionsSettings.save_forge_token(project: @current_org.agent_project, forge: params[:forge],
      token: params[:token], email: params[:email]), "Token saved"
  end

  def remove_forge_token
    answer AgentSessionsSettings.remove_forge_token(project: @current_org.agent_project, forge: params[:forge]), "Token removed"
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
  def entries(name = :captured_repositories)
    Array(params[name]).map(&:to_s).reject(&:blank?)
  end

  def require_admin
    head :forbidden unless admin?
  end

  def require_agent_project
    redirect_to(page_path, alert: "Turn on Agent sessions first.") unless @current_org.agent_project
  end

  def admin?
    @current_org.organization_users.find_by(user: current_user)&.admin? || false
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
        task_list_repositories: project&.task_list_repositories || [],
        artifact_retention_days: project&.artifact_retention_days,
        confirmations: project ? AgentSessionsSettings.confirmations(project) : [],
        pr_states: project && AgentSessionsSettings.pr_states(project),
      },
      notice_text: AgentSessionsSettings::NOTICE,
      can_manage: admin?,
    }
  end
end
