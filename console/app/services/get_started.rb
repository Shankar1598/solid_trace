# frozen_string_literal: true

# The steps of Settings → Get started for one person in one Organization.
# Each step gives its content, and the real state that marks it done.
class GetStarted
  # An own upload in this window marks this machine as set up.
  UPLOAD_WINDOW = 30.days
  EVENT_STORE_TIMEOUT = 5

  def initialize(user:, organization:, console_url:, ingest_url:)
    @user = user
    @organization = organization
    @console_url = console_url
    @ingest_url = ingest_url
  end

  def recording
    {
      on: project.present?,
      repositories: project&.captured_repositories || [],
      can_turn_on: organization.admin?(user),
      agent_sessions_path: routes.agent_session_settings_path(org_slug: organization.slug),
    }
  end

  def machine
    setup = CaptureSetup.props(organization: organization, version: Rails.application.config.x.solidtrace_version,
                               console_url: @console_url, ingest_url: @ingest_url)
    {
      setup_command: setup[:setup_command],
      version_note: setup[:version_note],
      trouble: setup.slice(:install_prompt, :install_command, :plugin_commands, :plugin_check_command,
                           :login_command, :status_command),
    }
  end

  def capture_on?
    project.present?
  end

  # EventStore takes an upload only with a live sign-in token, and it keeps
  # the token's person on the Agent session. So an own Agent session that is
  # not a Run's shows that a signed-in client of this person uploaded.
  # Nil when EventStore does not answer.
  def machine_done
    return false unless project

    rows = EventStore.agent_sessions!(project_id: project.id, from: UPLOAD_WINDOW.ago, to: Time.current, user_id: user.id,
                                      run: "none", limit: 1, read_timeout: EVENT_STORE_TIMEOUT)["agent_sessions"]
    rows.any? { |row| row["user_id"] == user.id && row["run_id"].blank? }
  rescue EventStore::Unavailable, EventStore::Rejected
    nil
  end

  def factory_on?
    Dispatcher.on?(organization)
  end

  def dev_environments
    return nil unless factory_on?

    on_since = DevEnvironmentSignIn.new(user: user, organization: organization).on_since
    {
      sign_in: { on_since: on_since&.iso8601, path: routes.dev_environment_sign_in_path(org_slug: organization.slug) },
      forge_token_path: forge_token_path,
    }
  end

  # The Personal Bitbucket token's state, with no secret. Step 2 is done
  # when it has set_at.
  def forge_token
    return nil unless factory_on?

    { set_at: PersonToken.new(kind: "forge_token", user: user, organization: organization).set_at, path: forge_token_path, error: nil }
  rescue Dispatcher::Refused, Dispatcher::Unavailable => e
    { set_at: nil, path: forge_token_path, error: FactorySettings.message(e) }
  end

  def mcp
    { done: mcp_done?, **ApiTokensPage.props(user: user, console_url: @console_url) }
  end

  private

  attr_reader :user, :organization

  # A Signed-in client in this Organization, or an own API token, with the
  # mcp scope. A token with no scopes acts as you through MCP, so it counts.
  # A dev environment's sign-in token has the scope too, but it is not this
  # person's Claude.
  def mcp_done?
    signed_in = user.oauth_grants.signed_in_clients.any? do |grant|
      grant.organization_id == organization.id && grant.scopes.include?(Oauth::Scopes::MCP)
    end
    signed_in || user.api_tokens.where(parent_id: nil).any? { |token| mcp_token?(token) }
  end

  def mcp_token?(token)
    token.effective_scopes.include?(Oauth::Scopes::MCP) && !token.sign_in? && token.live? &&
      (token.organization_id.nil? || token.organization_id == organization.id)
  end

  def forge_token_path
    routes.user_forge_token_path(org_slug: organization.slug)
  end

  def project
    return @project if defined?(@project)

    @project = organization.agent_project
  end

  def routes
    Rails.application.routes.url_helpers
  end
end
