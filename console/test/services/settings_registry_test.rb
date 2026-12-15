# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class SettingsRegistryTest < ActiveSupport::TestCase
  setup do
    @acme = create(:organization, name: "Acme", slug: "acme")
    @admin = create(:user, name: "Ada")
    create(:organization_user, organization: @acme, user: @admin, role: :admin)
    @member = create(:user, name: "Bob")
    create(:organization_user, organization: @acme, user: @member, role: :member)
    @root = create(:user, name: "Grace", instance_admin: true)
    create(:organization_user, organization: @acme, user: @root, role: :admin)
  end

  def registry(user = @admin, instance: false)
    SettingsRegistry.new(user: user, organization: @acme, instance: instance)
  end

  def turn_on(entries = [ "github.com/acme/shop" ])
    registry.write("agent_sessions.captured_repositories", entries, confirmed: true)
    @acme.reload
  end

  test "every key is unique, and each entry has a scope, a type and a paragraph of description" do
    entries = registry(@root, instance: true).entries
    create(:organization, slug: "other")

    assert_equal entries.map(&:key).uniq.size, entries.size
    entries.each do |entry|
      assert_includes SettingsRegistry::SCOPES, entry.scope, entry.key
      assert_includes %i[integer string string_list boolean secret], entry.type, entry.key
      assert_operator entry.description.length, :>, 40, entry.key
      assert_not_includes entry.description, "\n", entry.key
    end
  end

  test "the instance settings are listed only to an instance admin with an instance credential" do
    assert_empty registry(@admin).list(scope: "instance")
    assert_empty registry(@admin, instance: true).list(scope: "instance")
    assert_empty registry(@root).list(scope: "instance"), "a credential that one Organization limits does not reach the install"
    assert_includes registry(@root, instance: true).list(scope: "instance").map { it[:key] }, "instance.logs_read_threads"
  end

  test "a member reads the organization and agent_sessions settings but can not change them" do
    member = registry(@member)

    assert_equal 4, member.list(scope: "organization").size
    assert member.list.none? { it[:can_change] }
    error = assert_raises(SettingsRegistry::Refused) { member.write("organization.name", "Evil") }
    assert_equal "Only an Organization admin can change organization.name.", error.message
    assert_equal "Acme", @acme.reload.name
  end

  test "an unknown key and a read-only fact are refused" do
    assert_equal "No setting nope. list_settings lists them.", assert_raises(SettingsRegistry::Refused) { registry.get("nope") }.message
    error = assert_raises(SettingsRegistry::Refused) { registry.write("agent_sessions.pr_states_errors", 0) }
    assert_equal "agent_sessions.pr_states_errors is read-only.", error.message
  end

  test "organization.name and slug change as the page changes them, with the model's errors" do
    outcome = registry.write("organization.name", "Acme Inc")
    assert outcome.done?
    assert_equal "Acme Inc", @acme.reload.name

    blank = registry.write("organization.name", "")
    assert_equal [ "can't be blank" ], blank.errors[:name]
    assert_equal "Acme Inc", @acme.reload.name

    bad = registry.write("organization.slug", "Not A Slug")
    assert_equal [ "only allows lowercase letters, numbers, and hyphens" ], bad.errors[:slug]
    assert_equal "acme", @acme.reload.slug

    moved = registry.write("organization.slug", "acme-new")
    assert moved.done?
    assert_equal [ "The links with the old slug do not work now." ], moved.notes
    assert_equal "acme-new", @acme.reload.slug
  end

  test "require_two_factor needs an admin who has Two-factor, as the page does" do
    assert_not registry.as_json(registry.find("organization.require_two_factor"))[:can_change]
    error = assert_raises(SettingsRegistry::Refused) { registry.write("organization.require_two_factor", true) }
    assert_match "Only an admin who has Two-factor can change Require two-factor.", error.message

    @admin.update!(authenticator_secret: ROTP::Base32.random, authenticator_confirmed_at: Time.current)
    assert registry.write("organization.require_two_factor", "true").done?
    assert @acme.reload.require_two_factor
  end

  test "the Monitor status Integration is an id or null, and only a Slack, PagerDuty or email Integration of the Organization" do
    slack = @acme.integrations.create!(provider: "slack", name: "Alerts", settings: { "webhook_url" => "http://127.0.0.1:9/x" })
    factory = @acme.integrations.create!(provider: "factory", name: "Fixer")

    assert registry.write("organization.monitor_status_integration_id", slack.id.to_s).done?
    assert_equal slack, @acme.reload.monitor_status_integration
    row = registry.get("organization.monitor_status_integration_id")
    assert_equal slack.id, row[:value]
    assert_equal [ slack.id ], row[:choices].map { it[:id] }

    refused = registry.write("organization.monitor_status_integration_id", factory.id)
    assert_equal [ "must be a Slack, PagerDuty or email Integration of this Organization" ], refused.errors[:monitor_status_integration]
    assert_equal slack, @acme.reload.monitor_status_integration

    assert registry.write("organization.monitor_status_integration_id", nil).done?
    assert_nil @acme.reload.monitor_status_integration_id
    assert_equal [ "must be a whole number or null" ], registry.write("organization.monitor_status_integration_id", "abc").errors["organization.monitor_status_integration_id"]
  end

  test "captured repositories turn Agent sessions on with the confirm, and refuse a new entry without it" do
    refused = registry.write("agent_sessions.captured_repositories", [ "github.com/acme/shop" ])
    assert_equal [ "is needed: confirm that you told the engineers" ], refused.errors[:confirmed]
    assert_nil @acme.reload.agent_project

    empty = registry.write("agent_sessions.captured_repositories", [], confirmed: true)
    assert_equal [ "need at least one repository to turn on Agent sessions" ], empty.errors[:captured_repositories]

    done = registry.write("agent_sessions.captured_repositories", "github.com/acme/shop\ngithub.com/acme/*", confirmed: "true")
    assert done.done?
    assert_equal [ "Agent sessions are on now." ], done.notes
    assert_equal [ "github.com/acme/shop", "github.com/acme/*" ], @acme.reload.agent_project.captured_repositories
    assert_equal [ "github.com/acme/shop", "github.com/acme/*" ], registry.get("agent_sessions.captured_repositories")[:value]

    again = registry.write("agent_sessions.captured_repositories", [ "github.com/acme/shop", "github.com/acme/new" ])
    assert_equal [ "is needed: confirm that you told the engineers" ], again.errors[:confirmed]

    assert registry.write("agent_sessions.captured_repositories", [ "github.com/acme/shop" ]).done?, "a removal needs no confirm"
    bad = registry.write("agent_sessions.captured_repositories", [ "https://github.com/acme/shop.git" ], confirmed: true)
    assert_match "must each be host/workspace/name", bad.errors[:captured_repositories].first
  end

  test "each confirm is recorded and history lists it, newest first" do
    turn_on
    registry.write("agent_sessions.captured_repositories", [ "github.com/acme/shop", "github.com/acme/api" ], confirmed: true)

    history = registry.history

    assert_equal [ [ "Ada", [ "github.com/acme/api" ] ], [ "Ada", [ "github.com/acme/shop" ] ] ], history.map { [ it[:user], it[:entries] ] }
    assert_equal 1, registry.history(limit: 1).size
    assert_empty SettingsRegistry.new(user: @admin, organization: create(:organization)).history
  end

  test "task lists, artifact retention and the forge tokens need the Agent Project first" do
    {
      "agent_sessions.task_list_repositories" => [ "github.com/acme/shop" ],
      "agent_sessions.artifact_retention_days" => 30,
      "agent_sessions.github_token" => "ghp_x",
      "agent_sessions.bitbucket_email" => "a@example.com",
    }.each do |key, value|
      assert_equal [ "Turn on Agent sessions first." ], registry.write(key, value).errors[:base], key
    end
  end

  test "task lists and artifact retention call the page's services and keep their errors" do
    turn_on

    assert registry.write("agent_sessions.task_list_repositories", [ "github.com/acme/shop" ]).done?
    assert_equal [ "github.com/acme/shop" ], @acme.reload.agent_project.task_list_repositories
    outside = registry.write("agent_sessions.task_list_repositories", [ "github.com/acme/other" ])
    assert_match "must each be a captured repository", outside.errors[:task_list_repositories].first

    assert registry.write("agent_sessions.artifact_retention_days", "45").done?
    assert_equal 45, @acme.reload.agent_project.artifact_retention_days
    assert_equal [ "must be a whole number" ], registry.write("agent_sessions.artifact_retention_days", "many").errors["agent_sessions.artifact_retention_days"]
    assert registry.write("agent_sessions.artifact_retention_days", 0).errors[:artifact_retention_days].present?
  end

  test "a secret is written, read as set, unset or unreadable, and never read as its value" do
    turn_on
    assert_equal "unset", registry.get("agent_sessions.github_token")[:secret_state]

    assert registry.write("agent_sessions.github_token", "ghp_secret").done?
    row = registry.get("agent_sessions.github_token")
    assert_equal "set", row[:secret_state]
    assert_not row.key?(:value)
    assert_not_includes row.to_json, "ghp_secret"

    registry.write("agent_sessions.github_token", nil)
    other_key = ActiveRecord::Encryption::DerivedSecretKeyProvider.new("another secret")
    ActiveRecord::Encryption.with_encryption_context(key_provider: other_key) { @acme.reload.agent_project.update!(github_token: "gh-token") }
    assert_equal "unreadable", registry.get("agent_sessions.github_token")[:secret_state]

    assert registry.write("agent_sessions.github_token", "ghp_again").done?, "an unreadable token is saved again"
    assert_equal "set", registry.get("agent_sessions.github_token")[:secret_state]
    registry.write("agent_sessions.github_token", nil)
    ActiveRecord::Encryption.with_encryption_context(key_provider: other_key) { @acme.reload.agent_project.update!(github_token: "gh-token") }
    assert registry.write("agent_sessions.github_token", nil).done?, "an unreadable token is removed"
    assert_equal "unset", registry.get("agent_sessions.github_token")[:secret_state]

    assert_equal [ "can't be blank: give null to remove it" ], registry.write("agent_sessions.github_token", " ").errors["agent_sessions.github_token"]
    assert registry.write("agent_sessions.github_token", nil).done?
    assert_equal "unset", registry.get("agent_sessions.github_token")[:secret_state]
  end

  test "the Bitbucket token keeps its email, and removing the token removes the email" do
    turn_on
    assert registry.write("agent_sessions.bitbucket_email", "ada@example.com").done?
    assert registry.write("agent_sessions.bitbucket_token", "bb-token").done?

    project = @acme.reload.agent_project
    assert_equal [ "ada@example.com", "bb-token" ], [ project.bitbucket_email, project.bitbucket_token ]

    assert registry.write("agent_sessions.bitbucket_token", nil).done?
    project.reload
    assert_nil project.bitbucket_email
    assert_nil project.bitbucket_token
  end

  test "the PR states facts are read-only and come from the same service as the page" do
    turn_on
    project = @acme.agent_project
    project.pull_request_states.create!(url: "https://github.com/acme/shop/pull/1", error: "401", checked_at: Time.utc(2026, 10, 3, 9))

    assert_equal 1, registry.get("agent_sessions.pr_states_errors")[:value]
    assert_equal "2026-10-03T09:00:00Z", registry.get("agent_sessions.pr_states_last_good_read")[:value]
    assert_not registry.get("agent_sessions.pr_states_errors")[:can_change]
  end

  test "every integer entry refuses a value outside its min and max, with the service's own error" do
    turn_on
    stub_request(:post, %r{/redaction-patterns/check\z}).to_return(status: 200, headers: { "Content-Type" => "application/json" }, body: { errors: [] }.to_json)
    root = registry(@root, instance: true)

    root.entries.select { it.type == :integer && (it.min || it.max) }.each do |entry|
      assert root.write(entry.key, entry.min, confirmed: false).done?, "#{entry.key} takes its min #{entry.min}" if entry.min
      assert root.write(entry.key, entry.max).done?, "#{entry.key} takes its max #{entry.max}" if entry.max
      assert_not root.write(entry.key, entry.min - 1).done?, "#{entry.key} refuses below #{entry.min}" if entry.min
      assert_not root.write(entry.key, entry.max + 1).done?, "#{entry.key} refuses above #{entry.max}" if entry.max
    end
  end

  test "instance settings change through InstanceSetting, with its errors and the Passkeys confirm" do
    root = registry(@root, instance: true)

    assert root.write("instance.logs_read_threads", "8").done?
    assert_equal 8, InstanceSetting.current.logs_read_threads
    assert root.write("instance.logs_read_threads", 65).errors[:logs_read_threads].present?
    assert_equal [ "must be true or false" ], root.write("instance.log_all_reads", "maybe").errors["instance.log_all_reads"]
    assert root.write("instance.log_all_reads", "on").done?
    assert InstanceSetting.current.log_all_reads

    assert_match "must be http:// or https://", root.write("instance.ingest_url", "ftp://x").errors[:ingest_url].first
    assert root.write("instance.ingest_url", "https://ingest.example.com").done?
    assert root.write("instance.ingest_url", nil).done?
    assert_nil InstanceSetting.current.ingest_url
  end

  test "redaction patterns are the whole list, checked by EventStore" do
    stub_request(:post, %r{/redaction-patterns/check\z}).to_return(status: 200, headers: { "Content-Type" => "application/json" },
      body: { errors: [] }.to_json)
    root = registry(@root, instance: true)

    assert root.write("instance.redaction_patterns", [ "acme_live_[a-z0-9]{16}", "tok_[a-z]+" ]).done?
    assert_equal [ "acme_live_[a-z0-9]{16}", "tok_[a-z]+" ], root.get("instance.redaction_patterns")[:value]

    stub_request(:post, %r{/redaction-patterns/check\z}).to_return(status: 200, headers: { "Content-Type" => "application/json" },
      body: { errors: [ { pattern: "pw=.+", error: "can match a quote." } ] }.to_json)
    refused = root.write("instance.redaction_patterns", [ "pw=.+" ])
    assert_equal [ "pw=.+: can match a quote" ], refused.errors[:redaction_patterns]
    assert_equal [ "acme_live_[a-z0-9]{16}", "tok_[a-z]+" ], InstanceSetting.current.redaction_patterns

    assert root.write("instance.redaction_patterns", []).done?
    assert_empty InstanceSetting.current.redaction_patterns
  end

  test "the SMTP settings change through update_email, and the password is a secret" do
    root = registry(@root, instance: true)

    assert_equal [ "can't be blank" ], root.write("instance.smtp_address", "smtp.example.com").errors[:mail_from],
      "the sender comes first: the host needs it"
    assert root.write("instance.mail_from", "SolidTrace <alerts@example.com>").done?
    assert root.write("instance.smtp_address", "smtp.example.com").done?
    assert root.write("instance.smtp_username", "apikey").done?
    assert root.write("instance.smtp_password", "s3cret-pass").done?
    settings = InstanceSetting.current
    assert_equal [ "smtp.example.com", "apikey", "s3cret-pass" ], [ settings.smtp_address, settings.smtp_username, settings.smtp_password ]
    assert_equal "set", root.get("instance.smtp_password")[:secret_state]
    assert_not_includes root.list(scope: "instance").to_json, "s3cret-pass"

    assert_equal [ "isn't an email address, like SolidTrace <alerts@example.com>" ], root.write("instance.mail_from", "nonsense").errors[:mail_from]
    assert root.write("instance.smtp_password", nil).done?
    assert_equal "unset", root.get("instance.smtp_password")[:secret_state]
    assert root.write("instance.smtp_port", 465).done?
    assert_equal 465, InstanceSetting.current.smtp_port
  end

  test "the Dispatcher URLs of an Organization are two settings, and an unknown slug is no setting" do
    root = registry(@root, instance: true)

    assert root.write("instance.dispatchers.acme.dispatcher_url", "http://10.0.0.5:8080").done?
    assert_equal "http://10.0.0.5:8080", @acme.reload.dispatcher_url
    assert_equal "http://10.0.0.5:8080", root.get("instance.dispatchers.acme.dispatcher_url")[:value]
    bad = root.write("instance.dispatchers.acme.dispatcher_webhook_url", "factory")
    assert_match "must be http:// or https://", bad.errors[:dispatcher_webhook_url].first
    assert root.write("instance.dispatchers.acme.dispatcher_url", nil).done?
    assert_nil @acme.reload.dispatcher_url
    assert_raises(SettingsRegistry::Refused) { root.get("instance.dispatchers.nowhere.dispatcher_url") }
  end

  test "an unreadable SMTP password is written again or removed, not raised on" do
    root = registry(@root, instance: true)
    root.write("instance.mail_from", "alerts@example.com")
    root.write("instance.smtp_username", "apikey")
    other_key = ActiveRecord::Encryption::DerivedSecretKeyProvider.new("another secret")
    ActiveRecord::Encryption.with_encryption_context(key_provider: other_key) { InstanceSetting.current.update!(smtp_password: "old") }
    assert_equal "unreadable", root.get("instance.smtp_password")[:secret_state]

    assert root.write("instance.smtp_password", "new").done?
    assert_equal [ "set", "new" ], [ root.get("instance.smtp_password")[:secret_state], InstanceSetting.current.smtp_password ]

    ActiveRecord::Encryption.with_encryption_context(key_provider: other_key) { InstanceSetting.current.update_column(:smtp_password, InstanceSetting.new(smtp_password: "old").smtp_password_before_type_cast) }
    assert root.write("instance.smtp_password", nil).done?
    assert_equal "unset", root.get("instance.smtp_password")[:secret_state]
  end

  test "an integer too large for the column is a refusal, not an exception" do
    root = registry(@root, instance: true)

    assert_equal [ "is too large: use a whole number below 2147483648" ],
      root.write("instance.default_log_retention_days", "99999999999999999999999").errors["instance.default_log_retention_days"]
  end

  test "the log filter hides the value of a setting, which can be a secret" do
    filter = ActiveSupport::ParameterFilter.new(Rails.application.config.filter_parameters)

    assert_equal({ "key" => "instance.smtp_password", "value" => "[FILTERED]" },
      filter.filter({ "key" => "instance.smtp_password", "value" => "hunter2" }))
    assert_equal "[FILTERED]", filter.filter({ "params" => { "arguments" => { "value" => "hunter2" } } }).dig("params", "arguments", "value")
  end
end
