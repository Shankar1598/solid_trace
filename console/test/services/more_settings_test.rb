# frozen_string_literal: true

require "test_helper"

class MoreSettingsTest < ActiveSupport::TestCase
  setup do
    @acme = create(:organization, name: "Acme", slug: "acme")
    @admin = create(:user, name: "Ada")
    create(:organization_user, organization: @acme, user: @admin, role: :admin)
    @member = create(:user, name: "Bob")
    create(:organization_user, organization: @acme, user: @member, role: :member)
  end

  test "the rows of Agent sessions are the registry's, without the key that the page's form edits" do
    box = MoreSettings.for(:agent_sessions, user: @admin, organization: @acme)

    registry = SettingsRegistry.new(user: @admin, organization: @acme).list(scope: "agent_sessions")
    assert_equal registry.reject { |row| row[:key] == "agent_sessions.captured_repositories" }, box[:rows]
    assert_equal "Use solidtrace to set Artifact Retention to 30 days", box[:prompt]
  end

  test "a secret shows only its state" do
    SettingsRegistry.new(user: @admin, organization: @acme).write("agent_sessions.captured_repositories", [ "github.com/acme/shop" ], confirmed: true)
    SettingsRegistry.new(user: @admin, organization: @acme.reload).write("agent_sessions.github_token", "ghp-secret-value")

    rows = MoreSettings.for(:agent_sessions, user: @admin, organization: @acme.reload)[:rows].index_by { |row| row[:key] }

    assert_equal "set", rows.dig("agent_sessions.github_token", :secret_state)
    assert_not rows["agent_sessions.github_token"].key?(:value)
    assert_no_match "ghp-secret-value", rows.to_json
  end

  test "a member gets no box" do
    assert_nil MoreSettings.for(:agent_sessions, user: @member, organization: @acme)
  end
end
