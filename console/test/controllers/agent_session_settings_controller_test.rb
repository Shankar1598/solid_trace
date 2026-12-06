# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

# Organization settings → Agent sessions: an Admin turns on Agent sessions,
# which makes the Organization's Agent Project, and edits its captured
# repositories; members read them. A turn-on and each added entry need the
# confirm checkbox, and each confirm is recorded.
class AgentSessionSettingsControllerTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper
  include McpTestHelper

  setup do
    @organization = create(:organization)
    @admin = create(:user, name: "Ada")
    create(:organization_user, organization: @organization, user: @admin, role: :admin)
    @member = create(:user, name: "Bob")
    create(:organization_user, organization: @organization, user: @member, role: :member)
  end

  test "an Admin turns on Agent sessions with a captured repository and the confirm, which makes the Agent Project" do
    sign_in_as(@admin)

    turn_on([ "github.com/acme/shop" ], confirmed: "1")

    assert_redirected_to agent_session_settings_path(org_slug: @organization.slug)
    page = settings_page
    assert page["agent_sessions"]["on"]
    assert_equal [ "github.com/acme/shop" ], page["agent_sessions"]["captured_repositories"]
    assert_equal 180, page["agent_sessions"]["project"]["log_retention_days"]
    assert_equal 1, @organization.projects.count
  end

  test "a turn-on with no captured repository, or without the confirm, is refused and makes no Project" do
    sign_in_as(@admin)

    turn_on([ "" ], confirmed: "1")
    assert_equal [ "need at least one repository to turn on Agent sessions" ], inertia_errors["captured_repositories"]

    turn_on([ "github.com/acme/shop" ])
    assert inertia_errors["confirmed"].present?

    turn_on([ "github.com/acme/shop" ], confirmed: "0")
    assert inertia_errors["confirmed"].present?

    assert_not settings_page["agent_sessions"]["on"]
    assert_equal 0, @organization.projects.count
  end

  test "a refused turn-on with many malformed entries shows the page with its error" do
    sign_in_as(@admin)
    entries = (1..120).map { |n| "https://github.com/acme/repository-number-#{n}.git" }

    turn_on(entries, confirmed: "1")

    assert_response :success
    assert_match "https://github.com/acme/repository-number-120", inertia_errors["captured_repositories"].first
    assert_equal 0, @organization.projects.count
  end

  test "a second turn-on makes no second Agent Project and keeps the list" do
    sign_in_as(@admin)
    turn_on([ "github.com/acme/shop" ], confirmed: "1")

    turn_on([ "github.com/acme/other" ], confirmed: "1")

    assert_equal [ "Agent sessions are already on." ], inertia_errors["base"]
    assert_equal 1, @organization.projects.count
    assert_equal [ "github.com/acme/shop" ], settings_page["agent_sessions"]["captured_repositories"]
  end

  test "the Agent Project takes a free name when a Project has its slug" do
    create(:project, organization: @organization, name: "Agent sessions")
    sign_in_as(@admin)

    turn_on([ "github.com/acme/shop" ], confirmed: "1")

    assert_equal "Agent sessions 2", settings_page["agent_sessions"]["project"]["name"]
  end

  test "an entry is host/workspace/name or host/workspace/*, and other forms are refused at save" do
    sign_in_as(@admin)
    turn_on([ "GitHub.com/acme/shop.git", " gitlab.example.com/platform/* " ], confirmed: "1")
    assert_equal [ "github.com/acme/shop", "gitlab.example.com/platform/*" ], settings_page["agent_sessions"]["captured_repositories"]

    [ "github.com/acme", "github.com/acme/shop/api", "https://github.com/acme/shop", "git@github.com:acme/shop",
      "github.com/*/*", "github.com/*", "*/acme/shop", "github.com/acme/sh op", "github.com/../shop", "github.com/acme/sh*" ].each do |entry|
      save_list([ "github.com/acme/shop", entry ], confirmed: "1")

      assert inertia_errors["captured_repositories"].present?, "#{entry.inspect} should be refused"
    end
    assert_equal [ "github.com/acme/shop", "gitlab.example.com/platform/*" ], settings_page["agent_sessions"]["captured_repositories"]
  end

  test "an added entry needs the confirm, a removed one doesn't, and each confirm records who, when and the entries" do
    sign_in_as(@admin)
    travel_to(Time.utc(2026, 11, 14, 9)) { turn_on([ "github.com/acme/shop" ], confirmed: "1") }

    save_list([ "github.com/acme/shop", "github.com/acme/api" ])
    assert inertia_errors["confirmed"].present?
    assert_equal [ "github.com/acme/shop" ], settings_page["agent_sessions"]["captured_repositories"]

    travel_to(Time.utc(2026, 11, 14, 10)) { save_list([ "github.com/acme/shop", "github.com/acme/api" ], confirmed: "1") }
    assert_redirected_to agent_session_settings_path(org_slug: @organization.slug)

    save_list([ "github.com/acme/api" ])
    assert_redirected_to agent_session_settings_path(org_slug: @organization.slug)
    save_list([])
    assert_redirected_to agent_session_settings_path(org_slug: @organization.slug)

    page = settings_page["agent_sessions"]
    assert_equal [], page["captured_repositories"]
    assert_equal [
      { "user" => "Ada", "at" => "2026-11-14T10:00:00Z", "entries" => [ "github.com/acme/api" ] },
      { "user" => "Ada", "at" => "2026-11-14T09:00:00Z", "entries" => [ "github.com/acme/shop" ] }
    ], page["confirmations"]
  end

  test "a member reads the list, and each write of theirs is 403" do
    agent_project = turn_on_as_admin
    sign_in_as(@member)

    page = settings_page
    assert_equal [ "github.com/acme/shop" ], page["agent_sessions"]["captured_repositories"]
    assert_equal false, page["can_manage"]

    save_list([ "github.com/acme/shop", "github.com/acme/api" ], confirmed: "1")
    assert_response :forbidden
    turn_on([ "github.com/acme/api" ], confirmed: "1")
    assert_response :forbidden
    assert_equal [ "github.com/acme/shop" ], agent_project.reload.captured_repositories
  end

  test "someone outside the Organization gets 404" do
    turn_on_as_admin
    outsider = create(:user)
    sign_in_as(outsider)

    get agent_session_settings_path(org_slug: @organization.slug)
    assert_response :not_found
    save_list([ "github.com/acme/api" ], confirmed: "1")
    assert_response :not_found
  end

  test "an Admin turns on the task list of a captured repository, with no confirm, and each member reads it" do
    agent_project = turn_on_as_admin
    sign_in_as(@admin)
    assert_equal [], settings_page["agent_sessions"]["task_list_repositories"]

    save_task_lists([ "GitHub.com/acme/shop" ])

    assert_redirected_to agent_session_settings_path(org_slug: @organization.slug)
    assert_equal [ "github.com/acme/shop" ], settings_page["agent_sessions"]["task_list_repositories"]
    assert_equal 1, agent_project.capture_confirmations.count

    save_task_lists([])
    assert_equal [], settings_page["agent_sessions"]["task_list_repositories"]

    save_task_lists([ "github.com/acme/shop" ])
    sign_in_as(@member)
    assert_equal [ "github.com/acme/shop" ], settings_page["agent_sessions"]["task_list_repositories"]
    save_task_lists([])
    assert_response :forbidden
    assert_equal [ "github.com/acme/shop" ], agent_project.reload.task_list_repositories
  end

  test "a task list of an entry that is not captured is refused, and a removed entry loses its task list" do
    agent_project = turn_on_as_admin
    sign_in_as(@admin)

    save_task_lists([ "github.com/acme/shop", "github.com/acme/api" ])
    assert_equal [ "must each be a captured repository, not github.com/acme/api" ], inertia_errors["task_list_repositories"]
    assert_equal [], agent_project.reload.task_list_repositories

    save_list([ "github.com/acme/shop", "github.com/acme/api" ], confirmed: "1")
    save_task_lists([ "github.com/acme/shop", "github.com/acme/api" ])
    save_list([ "github.com/acme/api" ])

    assert_redirected_to agent_session_settings_path(org_slug: @organization.slug)
    assert_equal [ "github.com/acme/api" ], agent_project.reload.task_list_repositories
  end

  test "a refused save of the captured repositories shows the saved entries and task lists" do
    agent_project = turn_on_as_admin
    sign_in_as(@admin)
    save_task_lists([ "github.com/acme/shop" ])

    save_list([ "github.com/acme/api" ])

    assert inertia_errors["confirmed"].present?
    page = JSON.parse(response.body)["props"]["agent_sessions"]
    assert_equal [ "github.com/acme/shop" ], page["captured_repositories"]
    assert_equal [ "github.com/acme/shop" ], page["task_list_repositories"]
    assert_equal [ "github.com/acme/shop" ], agent_project.reload.task_list_repositories
  end

  test "a save of the task lists checks its entries against the saved captured repositories" do
    agent_project = turn_on_as_admin
    stale = Project.find(agent_project.id)
    AgentSessionsSettings.save(project: agent_project, user: @admin, entries: [ "github.com/acme/api" ], confirmed: true)

    result = AgentSessionsSettings.save_task_lists(project: stale, entries: [ "github.com/acme/shop" ])

    assert_not result.done?
    assert_equal [], agent_project.reload.task_list_repositories
  end

  test "a save of the task lists before the turn-on is refused" do
    sign_in_as(@admin)

    save_task_lists([ "github.com/acme/shop" ])

    assert_redirected_to agent_session_settings_path(org_slug: @organization.slug)
    assert_equal 0, @organization.projects.count
  end

  test "an Admin changes the Agent Project's Retention as for any Project" do
    agent_project = turn_on_as_admin
    sign_in_as(@admin)

    patch project_path(agent_project, org_slug: @organization.slug), params: { project: { log_retention_days: "90" } }

    assert_redirected_to project_path(agent_project, org_slug: @organization.slug)
    assert_equal 90, settings_page["agent_sessions"]["project"]["log_retention_days"]
  end

  test "an Admin saves Artifact Retention, 90 days to start, from 1 to 3650 days" do
    agent_project = turn_on_as_admin
    sign_in_as(@admin)
    assert_equal 90, settings_page["agent_sessions"]["artifact_retention_days"]

    save_artifact_retention("7")
    assert_redirected_to agent_session_settings_path(org_slug: @organization.slug)
    assert_equal 7, agent_project.reload.artifact_retention_days
    assert_equal 7, settings_page["agent_sessions"]["artifact_retention_days"]

    [ "0", "3651", "2.5", "" ].each do |days|
      save_artifact_retention(days)
      assert inertia_errors["artifact_retention_days"].present?, days
      assert_equal 7, JSON.parse(response.body).dig("props", "agent_sessions", "artifact_retention_days"), days
      assert_equal 7, agent_project.reload.artifact_retention_days, days
    end
  end

  test "a member reads Artifact Retention, and a save of theirs is 403; before the turn-on there is none" do
    sign_in_as(@admin)
    assert_nil settings_page["agent_sessions"]["artifact_retention_days"]
    save_artifact_retention("7")
    assert_redirected_to agent_session_settings_path(org_slug: @organization.slug)

    agent_project = turn_on_as_admin
    sign_in_as(@member)
    assert_equal 90, settings_page["agent_sessions"]["artifact_retention_days"]
    save_artifact_retention("7")
    assert_response :forbidden
    assert_equal 90, agent_project.reload.artifact_retention_days
  end

  test "an Admin saves and removes the forge tokens of the PR states, and the page says only whether each is set" do
    agent_project = turn_on_as_admin
    sign_in_as(@admin)
    assert_equal({ "bitbucket_token" => "none", "bitbucket_email" => nil, "github_token" => "none", "checked_at" => nil, "errors" => 0 },
      settings_page["agent_sessions"]["pr_states"])

    save_forge_token("bitbucket", token: "bb-secret-token", email: "ada@acme.test")
    assert_redirected_to agent_session_settings_path(org_slug: @organization.slug)
    save_forge_token("github", token: "gh-secret-token")
    page = settings_page
    assert_equal [ "set", "ada@acme.test", "set" ], page["agent_sessions"]["pr_states"].values_at("bitbucket_token", "bitbucket_email", "github_token")
    assert_no_match "secret-token", response.body
    agent_project.reload
    assert_equal [ "bb-secret-token", "gh-secret-token" ], [ agent_project.bitbucket_token, agent_project.github_token ]

    delete forge_token_agent_session_settings_path(org_slug: @organization.slug), params: { forge: "bitbucket" }, headers: inertia
    assert_redirected_to agent_session_settings_path(org_slug: @organization.slug)
    agent_project.reload
    assert_equal [ nil, nil, "gh-secret-token" ], [ agent_project.bitbucket_token, agent_project.bitbucket_email, agent_project.github_token ]
  end

  test "a save with no token, or of a forge that Console does not know, is refused" do
    agent_project = turn_on_as_admin
    sign_in_as(@admin)

    save_forge_token("github", token: " ")
    assert_equal [ "can't be blank" ], inertia_errors["github_token"]
    save_forge_token("gitlab", token: "x")
    assert_equal [ "must be bitbucket or github" ], inertia_errors["forge"]
    assert_nil agent_project.reload.github_token
  end

  test "the page gives the newest good read of the PR states and how many have an error" do
    agent_project = turn_on_as_admin
    agent_project.pull_request_states.create!(url: "https://github.com/acme/shop/pull/1", state: "open", checked_at: Time.utc(2026, 12, 1, 9))
    agent_project.pull_request_states.create!(url: "https://github.com/acme/shop/pull/2", state: "open", checked_at: Time.utc(2026, 12, 2, 9),
      error: "read PR 2: GitHub answered 404")
    agent_project.pull_request_states.create!(url: "https://github.com/acme/shop/pull/3", error: "read PR 3: GitHub answered 401")
    sign_in_as(@member)

    assert_equal [ "2026-12-02T09:00:00Z", 2 ], settings_page["agent_sessions"]["pr_states"].values_at("checked_at", "errors")
  end

  test "a member's save or remove of a forge token is 403" do
    agent_project = turn_on_as_admin
    sign_in_as(@member)

    save_forge_token("github", token: "gh-secret-token")
    assert_response :forbidden
    delete forge_token_agent_session_settings_path(org_slug: @organization.slug), params: { forge: "github" }, headers: inertia
    assert_response :forbidden
    assert_nil agent_project.reload.github_token
  end

  test "a member runs a Query on the Agent Project's Logs, as for any Project" do
    agent_project = turn_on_as_admin
    query = stub_request(:post, "#{EventStore.base_url}/api/#{agent_project.id}/logs/query")
      .to_return(status: 200, body: { logs: [ { message: "a transcript line" } ] }.to_json)
    sign_in_as(@member)

    get query_project_logs_url(agent_project, org_slug: @organization.slug),
      params: { query: "", from: "2026-11-14T09:00:00Z", to: "2026-11-14T10:00:00Z" }

    assert_response :success
    assert_requested query
    assert_equal "a transcript line", response.parsed_body["logs"].first["message"]
  end

  test "the Agent Project gets no Log transform: a save of one is refused" do
    agent_project = turn_on_as_admin
    check = stub_request(:post, "#{EventStore.base_url}/api/#{agent_project.id}/logs/transform/check")
    stub_request(:get, "#{EventStore.base_url}/api/#{agent_project.id}/logs/transform/stats").to_return(status: 503)
    sign_in_as(@admin)

    patch project_log_transform_url(agent_project, org_slug: @organization.slug), params: { program: ".a = 1" },
      headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }

    assert_response :success
    page = JSON.parse(response.body)["props"]
    assert_equal [ LogTransformSave::AGENT_PROJECT ], page["errors"]["program"]
    assert_equal false, page["can_manage"]
    assert_not_requested check
    assert_nil agent_project.log_transform
  end

  test "the Agent Project gets no Log transform over MCP either" do
    agent_project = turn_on_as_admin

    answer = call_tool(:update_log_transform, user: @admin, organization: @organization.slug, project: agent_project.slug, program: ".a = 1")

    assert answer.error?
    assert_includes answer.text, LogTransformSave::AGENT_PROJECT
    assert_nil agent_project.log_transform
  end

  private

  def turn_on_as_admin
    AgentSessionsSettings.turn_on(organization: @organization, user: @admin, entries: [ "github.com/acme/shop" ], confirmed: true).project
  end

  # A new hash each time, as a request changes the headers it is given.
  def inertia
    { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }
  end

  # The errors of the last refused write, which renders the page again.
  def inertia_errors
    follow_redirect!(headers: inertia) if response.redirect?
    JSON.parse(response.body)["props"]["errors"] || {}
  end

  def turn_on(entries, confirmed: nil)
    post agent_session_settings_path(org_slug: @organization.slug),
      params: { captured_repositories: entries, confirmed: confirmed }.compact, headers: inertia
  end

  def save_list(entries, confirmed: nil)
    patch agent_session_settings_path(org_slug: @organization.slug),
      params: { captured_repositories: entries.presence || [ "" ], confirmed: confirmed }.compact, headers: inertia
  end

  def save_task_lists(entries)
    patch task_lists_agent_session_settings_path(org_slug: @organization.slug),
      params: { task_list_repositories: entries.presence || [ "" ] }, headers: inertia
  end

  def save_artifact_retention(days)
    patch artifact_retention_agent_session_settings_path(org_slug: @organization.slug),
      params: { artifact_retention_days: days }, headers: inertia
  end

  def save_forge_token(forge, token:, email: nil)
    patch forge_token_agent_session_settings_path(org_slug: @organization.slug),
      params: { forge: forge, token: token, email: email }.compact, headers: inertia
  end

  def settings_page
    get agent_session_settings_path(org_slug: @organization.slug),
      headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }
    assert_response :success
    assert_equal "Settings/AgentSessions", JSON.parse(response.body)["component"]
    JSON.parse(response.body)["props"]
  end
end
