# frozen_string_literal: true

# Organization settings → Agent sessions: the turn-on of Agent sessions,
# which makes the Organization's Agent Project, its captured repositories
# and their task lists, through AgentSessionsSettings, its Artifact
# Retention, and the forge tokens of the PR states. Each member
# reads the page; only the Organization's Admins turn on and save, and
# anyone else's write is 403. Someone outside the Organization gets 404
# (set_current_org).
class AgentSessionSettingsController < ApplicationController
  layout "dashboard"

  # How many of the newest confirms the page lists.
  CONFIRMATIONS_SHOWN = 20

  before_action :set_current_org
  before_action :require_admin, only: [ :create, :update, :task_lists, :artifact_retention, :forge_token, :remove_forge_token ]
  before_action :require_agent_project, only: [ :update, :task_lists, :artifact_retention, :forge_token, :remove_forge_token ]

  def show
    render inertia: "Settings/AgentSessions", props: page_props
  end

  # The turn-on: makes the Agent Project with the captured repositories.
  def create
    answer AgentSessionsSettings.turn_on(organization: @current_org, user: current_user, entries: entries, confirmed: params[:confirmed]),
      "Agent sessions turned on"
  end

  # A save of the captured repositories.
  def update
    answer AgentSessionsSettings.save(project: @current_org.agent_project, user: current_user, entries: entries,
      confirmed: params[:confirmed]), "Captured repositories saved"
  end

  # A save of the captured repositories whose agents are told to keep their
  # Agent tasks. No MCP tool names the captured repositories, so this
  # switch stays with them in Console.
  def task_lists
    answer AgentSessionsSettings.save_task_lists(project: @current_org.agent_project,
      entries: entries(:task_list_repositories)), "Task lists saved"
  end

  def artifact_retention
    answer AgentSessionsSettings.save_artifact_retention(project: @current_org.agent_project, days: params[:artifact_retention_days]),
      "Artifact Retention saved"
  end

  # A save of the token with which Console reads the PR states of a forge
  # (params[:forge]: bitbucket or github). The page never shows a token
  # again. No MCP tool saves one: a secret stays out of an API token's
  # reach.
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
        confirmations: project ? confirmations(project) : [],
        pr_states: project && pr_states(project),
      },
      notice_text: AgentSessionsSettings::NOTICE,
      can_manage: admin?,
    }
  end

  # Whether each forge token is set (never the token), the time of the
  # newest good read, and how many PRs have an error.
  def pr_states(project)
    states = project.pull_request_states
    {
      bitbucket_token: project.forge_token_status(:bitbucket_token), bitbucket_email: project.bitbucket_email,
      github_token: project.forge_token_status(:github_token),
      checked_at: states.maximum(:checked_at)&.utc&.iso8601, errors: states.where.not(error: nil).count,
    }
  end

  def confirmations(project)
    project.capture_confirmations.newest_first.includes(:user).limit(CONFIRMATIONS_SHOWN).map do |confirmation|
      { user: confirmation.user&.name, at: confirmation.created_at.utc.iso8601, entries: confirmation.entries }
    end
  end
end
