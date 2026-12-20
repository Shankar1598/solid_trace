# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class McpSettingsToolsTest < ActiveSupport::TestCase
  include McpTestHelper

  setup do
    @acme = create(:organization, name: "Acme", slug: "acme")
    @admin = create(:user, name: "Ada")
    create(:organization_user, organization: @acme, user: @admin, role: :admin)
    @member = create(:user, name: "Bob")
    create(:organization_user, organization: @acme, user: @member, role: :member)
    @root = create(:user, name: "Grace", instance_admin: true)
    create(:organization_user, organization: @acme, user: @root, role: :admin)
  end

  def turn_on
    answer = call_tool(:update_setting, user: @admin, key: "agent_sessions.captured_repositories",
      value: [ "github.com/acme/shop" ], confirmed: true)
    assert_not answer.error?, answer.text
  end

  test "the four tools are listed, and only update_setting writes" do
    tools = listed_tools(user: @admin).index_by { it[:name] }

    assert_equal [ true, true, true, false ], %w[list_settings list_settings_history get_capture_snippets update_setting]
      .map { tools.fetch(it).dig(:annotations, :readOnlyHint) }
    assert_equal %w[key value], tools.fetch("update_setting")[:inputSchema][:required].sort
  end

  test "list_settings_history does not name the Confirms table that Agent sessions no longer has" do
    description = listed_tools(user: @admin).find { it[:name] == "list_settings_history" }[:description]

    assert_not_includes description, "Confirms table"
  end

  test "list_settings answers each setting with its type, role, description and value, and links to the page" do
    answer = call_tool(:list_settings, user: @admin, scope: "organization")

    assert_not answer.error?, answer.text
    assert_equal "acme", answer.json["organization"]
    assert_equal %w[organization.name organization.slug organization.require_two_factor organization.monitor_status_integration_id],
      answer.json["settings"].map { it["key"] }
    name = answer.json["settings"].first
    assert_equal [ "string", "organization_admin", "Acme", true, false ], name.values_at("type", "role", "value", "can_change", "needs_confirm")
    assert name["description"].present?
    assert_equal "http://console.test/acme/settings/organization", answer.link
  end

  test "list_settings gives one key, and says so for an unknown one or a scope that does not exist" do
    one = call_tool(:list_settings, user: @admin, key: "agent_sessions.artifact_retention_days")
    assert_equal [ "integer", 1, 3650, nil ], one.json["settings"].first.values_at("type", "min", "max", "value")

    assert_equal "No setting nope. list_settings lists them.", call_tool(:list_settings, user: @admin, key: "nope").text
    assert call_tool(:list_settings, user: @admin, scope: "all").error?
  end

  test "a member reads the settings but can_change is false, and update_setting refuses with the role" do
    rows = call_tool(:list_settings, user: @member).json["settings"]
    assert rows.none? { it["can_change"] }

    refused = call_tool(:update_setting, user: @member, key: "organization.name", value: "Evil")

    assert refused.error?
    assert_equal "Only an Organization admin can change organization.name.", refused.text
    assert_equal "Acme", @acme.reload.name
  end

  test "update_setting changes the name and answers the setting, with the page's error for a bad slug" do
    answer = call_tool(:update_setting, user: @admin, key: "organization.name", value: "Acme Inc")

    assert_not answer.error?, answer.text
    assert_equal [ "organization.name", true, "Acme Inc" ], [ answer.json["key"], answer.json["saved"], answer.json.dig("setting", "value") ]

    bad = call_tool(:update_setting, user: @admin, key: "organization.slug", value: "No Good")
    assert_equal "Not saved: Slug only allows lowercase letters, numbers, and hyphens.", bad.text
    assert_equal "acme", @acme.reload.slug

    moved = call_tool(:update_setting, user: @admin, key: "organization.slug", value: "acme-two")
    assert_equal [ "The links with the old slug do not work now." ], moved.json["notes"]
  end

  test "a value must not be left out: null is the way to clear" do
    answer = run_tool(McpTools::UpdateSetting, user: @admin, key: "organization.name")

    assert answer.error?
    assert_match "value: null removes or clears", answer.text
  end

  test "captured repositories need the confirm, and the refusal shows the notice" do
    refused = call_tool(:update_setting, user: @admin, key: "agent_sessions.captured_repositories", value: [ "github.com/acme/shop" ])

    assert refused.error?
    assert_includes refused.text, AgentSessionsSettings::NOTICE
    assert_includes refused.text, "confirmed: true"
    assert_nil @acme.reload.agent_project

    done = call_tool(:update_setting, user: @admin, key: "agent_sessions.captured_repositories",
      value: [ "github.com/acme/shop" ], confirmed: true)
    assert_not done.error?, done.text
    assert_equal [ "Agent sessions are on now." ], done.json["notes"]
    assert_equal [ "github.com/acme/shop" ], @acme.reload.agent_project.captured_repositories
    assert_equal "http://console.test/acme/settings/agent_sessions", done.link
  end

  test "a secret is written and read only as its state, and null removes it" do
    turn_on

    written = call_tool(:update_setting, user: @admin, key: "agent_sessions.github_token", value: "ghp_supersecret")

    assert_not written.error?, written.text
    assert_equal "set", written.json.dig("setting", "secret_state")
    assert_not_includes written.text, "ghp_supersecret"
    assert_not_includes call_tool(:list_settings, user: @admin).text, "ghp_supersecret"
    assert_equal "ghp_supersecret", @acme.reload.agent_project.github_token

    removed = call_tool(:update_setting, user: @admin, key: "agent_sessions.github_token", value: nil)
    assert_equal "unset", removed.json.dig("setting", "secret_state")
  end

  test "task lists and artifact retention say to turn Agent sessions on first, then change" do
    refused = call_tool(:update_setting, user: @admin, key: "agent_sessions.artifact_retention_days", value: 30)
    assert_equal "Not saved: Turn on Agent sessions first.", refused.text

    turn_on
    done = call_tool(:update_setting, user: @admin, key: "agent_sessions.artifact_retention_days", value: "30")
    assert_equal 30, done.json.dig("setting", "value")
    assert call_tool(:update_setting, user: @admin, key: "agent_sessions.artifact_retention_days", value: 4000).error?
    assert_equal 30, @acme.reload.agent_project.artifact_retention_days
  end

  test "the Monitor status Integration changes by id, as set_monitor_status_integration does" do
    slack = @acme.integrations.create!(provider: "slack", name: "Alerts", settings: { "webhook_url" => "http://127.0.0.1:9/x" })

    answer = call_tool(:update_setting, user: @admin, key: "organization.monitor_status_integration_id", value: slack.id)

    assert_not answer.error?, answer.text
    assert_equal slack, @acme.reload.monitor_status_integration
    assert_equal [ slack.id ], answer.json.dig("setting", "choices").map { it["id"] }
    assert call_tool(:update_setting, user: @admin, key: "organization.monitor_status_integration_id", value: nil).json["saved"]
    assert_nil @acme.reload.monitor_status_integration_id
  end

  test "the instance settings show only to an instance admin, and not through a sign-in of one Organization" do
    assert_empty call_tool(:list_settings, user: @admin, scope: "instance").json["settings"]
    refused = call_tool(:update_setting, user: @admin, key: "instance.logs_read_threads", value: 4)
    assert_equal "No setting instance.logs_read_threads. list_settings lists them.", refused.text

    rows = call_tool(:list_settings, user: @root, scope: "instance").json["settings"]
    assert_includes rows.map { it["key"] }, "instance.smtp_password"
    assert_equal "unset", rows.find { it["key"] == "instance.smtp_password" }["secret_state"]

    answer = call_tool(:update_setting, user: @root, key: "instance.logs_read_threads", value: 4)
    assert_not answer.error?, answer.text
    assert_equal 4, InstanceSetting.current.logs_read_threads
    assert_equal "http://console.test/acme/settings/instance", answer.link

    bound = McpServer.build(user: @root, request_url: McpTestHelper::CONSOLE_URL, organization: @acme)
    result = bound.handle({ jsonrpc: "2.0", id: 1, method: "tools/call",
      params: { name: "update_setting", arguments: { key: "instance.logs_read_threads", value: 5 } } })
    assert result[:result][:isError]
    assert_equal 4, InstanceSetting.current.logs_read_threads
  end

  test "the passkeys refusal of the Console URL asks for the confirm" do
    PasskeyOffer.stub(:stranded_by_change, "2 Passkeys of 1 user would stop working.") do
      refused = call_tool(:update_setting, user: @root, key: "instance.console_url", value: "http://other.example.com")
      assert_equal "Not saved: 2 Passkeys of 1 user would stop working. Tell the person, and call again with confirmed: true to change it anyway.", refused.text

      done = call_tool(:update_setting, user: @root, key: "instance.console_url", value: "http://other.example.com", confirmed: true)
      assert_not done.error?, done.text
    end
    assert_equal "http://other.example.com", InstanceSetting.current.console_url
  end

  test "list_settings_history lists the confirms, newest first, and a member reads it" do
    turn_on
    call_tool(:update_setting, user: @admin, key: "agent_sessions.captured_repositories",
      value: [ "github.com/acme/shop", "github.com/acme/api" ], confirmed: true)

    answer = call_tool(:list_settings_history, user: @member)

    assert_equal [ [ "Ada", [ "github.com/acme/api" ] ], [ "Ada", [ "github.com/acme/shop" ] ] ],
      answer.json["confirmations"].map { it.values_at("user", "entries") }
    assert_equal 1, call_tool(:list_settings_history, user: @member, limit: 1).json["confirmations"].size
    assert call_tool(:list_settings_history, user: @member, limit: 0).error?
  end

  test "get_capture_snippets gives the telemetry and the managed settings that the page shows" do
    off = call_tool(:get_capture_snippets, user: @member, kind: "telemetry")
    assert off.error?
    assert_match "Agent sessions are off", off.text

    managed = call_tool(:get_capture_snippets, user: @member, kind: "managed_settings")
    assert_equal [ "solidtrace@solidtrace" ], JSON.parse(managed.json["snippet"])["enabledPlugins"].keys

    turn_on
    telemetry = call_tool(:get_capture_snippets, user: @member, kind: "telemetry")
    env = JSON.parse(telemetry.json["snippet"]).fetch("env")
    assert_equal "1", env["CLAUDE_CODE_ENABLE_TELEMETRY"]
    assert_equal "Authorization=Bearer <key>", env["OTEL_EXPORTER_OTLP_HEADERS"]
    assert_match "no key yet", telemetry.json["notes"].first

    both = JSON.parse(call_tool(:get_capture_snippets, user: @member, kind: "managed_settings", with_telemetry: true).json["snippet"])
    assert_equal [ "enabledPlugins", "env", "extraKnownMarketplaces" ], both.keys.sort
    assert call_tool(:get_capture_snippets, user: @member, kind: "other").error?
  end

  test "get_capture_snippets is the way to the JSON now that no page shows it, and links to Get started" do
    tool = listed_tools(user: @member).index_by { it[:name] }.fetch("get_capture_snippets")
    assert_not_includes tool[:description], "Capture setup"

    answer = call_tool(:get_capture_snippets, user: @member, kind: "managed_settings")
    assert_equal "http://console.test/acme/settings", answer.link
  end

  test "the Agent sessions options that left the page stay settable: task lists, the Bitbucket token and email, and the PR state facts" do
    turn_on

    lists = call_tool(:update_setting, user: @admin, key: "agent_sessions.task_list_repositories", value: [ "github.com/acme/shop" ])
    assert_not lists.error?, lists.text
    assert_equal [ "github.com/acme/shop" ], @acme.reload.agent_project.task_list_repositories

    email = call_tool(:update_setting, user: @admin, key: "agent_sessions.bitbucket_email", value: "ada@acme.test")
    assert_not email.error?, email.text
    token = call_tool(:update_setting, user: @admin, key: "agent_sessions.bitbucket_token", value: "bb-supersecret")
    assert_not token.error?, token.text
    assert_equal [ "bb-supersecret", "ada@acme.test" ], @acme.reload.agent_project.then { [ it.bitbucket_token, it.bitbucket_email ] }

    facts = call_tool(:list_settings, user: @member, scope: "agent_sessions").json["settings"].index_by { it["key"] }
    assert_equal [ false, false ], facts.values_at("agent_sessions.pr_states_last_good_read", "agent_sessions.pr_states_errors").map { it["can_change"] }
    assert_equal 0, facts.dig("agent_sessions.pr_states_errors", "value")
  end
end
