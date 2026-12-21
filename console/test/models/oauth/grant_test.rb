# frozen_string_literal: true

require "test_helper"

class Oauth::GrantTest < ActiveSupport::TestCase
  setup do
    user = create(:user)
    organization = create(:organization)
    create(:organization_user, organization: organization, user: user)
    @grant = Oauth::Grant.create!(user: user, client: Oauth::Client.first_party, organization: organization,
                                  scopes: [ "mcp" ], resources: [ "https://console.example.com/mcp" ],
                                  approved_via: "device", approved_at: Time.current)
  end

  test "cli_version reads the version from the SolidTrace CLI's User-Agent only" do
    assert_equal "v0.34.4", Oauth::Grant.cli_version("solidtrace/v0.34.4")
    assert_equal "v1.2.3-rc.1", Oauth::Grant.cli_version("solidtrace/v1.2.3-rc.1")
    assert_equal "dev", Oauth::Grant.cli_version("solidtrace/dev")

    [ nil, "", "solidtrace/", "solidtrace/latest", "Solidtrace/v0.34.4", "solidtrace/v0.34.4 extra",
      "claude-code/2.1.0", "Mozilla/5.0 solidtrace/v0.34.4", "solidtrace/v1.2.3-#{'a' * 60}" ].each do |agent|
      assert_nil Oauth::Grant.cli_version(agent), agent.inspect
    end
  end

  test "touch_last_used writes the CLI version when it changes, also inside the minute, and keeps it for other clients" do
    start = Time.current.change(usec: 0)
    travel_to(start) { @grant.touch_last_used(user_agent: "solidtrace/v0.34.4") }
    assert_equal [ "v0.34.4", start ], @grant.reload.values_at(:client_version, :last_used_at)

    travel_to(start + 10.seconds) { @grant.touch_last_used(user_agent: "solidtrace/v0.35.0") }
    assert_equal [ "v0.35.0", start ], @grant.reload.values_at(:client_version, :last_used_at)

    travel_to(start + 2.minutes) { @grant.touch_last_used(user_agent: "claude-code/2.1.0") }
    assert_equal [ "v0.35.0", start + 2.minutes ], @grant.reload.values_at(:client_version, :last_used_at)
  end

  test "touch_last_used does not write when the version is the same and the last use is less than a minute ago" do
    @grant.update_columns(client_version: "v0.34.4", last_used_at: 10.seconds.ago)

    assert_no_queries_match(/UPDATE/) { @grant.touch_last_used(user_agent: "solidtrace/v0.34.4") }
  end
end
