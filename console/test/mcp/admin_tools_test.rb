# frozen_string_literal: true

require "test_helper"

class McpAdminToolsTest < ActiveSupport::TestCase
  include McpTestHelper
  include ActionMailer::TestHelper

  setup do
    @acme = create(:organization, name: "Acme", slug: "acme")
    @admin = create(:user, name: "Ada", email: "ada@example.com")
    create(:organization_user, organization: @acme, user: @admin, role: :admin)
    @member = create(:user, name: "Bob", email: "bob@example.com")
    create(:organization_user, organization: @acme, user: @member, role: :member)
    @shop = create(:project, organization: @acme, name: "Shop", slug: "shop")
    @key = @shop.project_keys.create!
  end

  test "create_project makes a member's Project with its first key, linking to its page" do
    answer = call_tool(:create_project, user: @member, name: "Checkout", description: "The checkout service", log_retention_days: 7,
      trace_retention_days: 3)

    assert_not answer.error?, answer.text
    made = @acme.projects.find_by!(slug: "checkout")
    assert_equal({ "id" => made.id, "name" => "Checkout", "slug" => "checkout", "description" => "The checkout service",
                   "log_retention_days" => 7, "trace_retention_days" => 3 }, answer.json["project"])
    key = made.project_keys.sole
    assert_equal key.public_key, answer.json.dig("key", "public_key")
    assert_equal "http://#{key.public_key}@console.test:4000/#{made.id}", answer.json.dig("key", "dsn")
    assert_equal "http://console.test/acme/projects/checkout", answer.link
  end

  test "create_project won't make a Project without a name" do
    answer = call_tool(:create_project, user: @admin, name: "  ")

    assert answer.error?
    assert_equal "Not saved: Name can't be blank.", answer.text
    assert_equal 1, @acme.projects.count
  end

  test "an admin's update_project describes the Project and keeps what it leaves out; a member's is refused" do
    @shop.update!(log_retention_days: 7)

    refused = call_tool(:update_project, user: @member, project: "shop", description: "The storefront")
    assert_equal "Only an Organization admin can change a Project's settings.", refused.text
    assert_nil @shop.reload.description

    answer = call_tool(:update_project, user: @admin, project: "shop", description: "The storefront")
    assert_not answer.error?, answer.text
    assert_equal "The storefront", @shop.reload.description
    assert_equal 7, @shop.log_retention_days
    assert_equal "The storefront", answer.json.dig("project", "description")
    assert_equal "http://console.test/acme/projects/shop", answer.link

    call_tool(:update_project, user: @admin, project: "shop", description: "", log_retention_days: 14)
    assert_nil @shop.reload.description
    assert_equal 14, @shop.log_retention_days
  end

  test "an admin's update_project sets the Project's trace Retention; a member's is refused" do
    refused = call_tool(:update_project, user: @member, project: "shop", trace_retention_days: 3)
    assert refused.error?
    assert_nil @shop.reload.trace_retention_days

    answer = call_tool(:update_project, user: @admin, project: "shop", trace_retention_days: 3)
    assert_not answer.error?, answer.text
    assert_equal 3, @shop.reload.trace_retention_days
    assert_equal 3, answer.json.dig("project", "trace_retention_days")

    bad = call_tool(:update_project, user: @admin, project: "shop", trace_retention_days: 0)
    assert_equal "Not saved: Trace retention days must be greater than 0.", bad.text
    assert_equal 3, @shop.reload.trace_retention_days
  end

  test "an admin's update_project sets the Agent Project's Artifact Retention, and no other Project's" do
    agent_project = AgentSessionsSettings.turn_on(organization: @acme, user: @admin, entries: [ "github.com/acme/shop" ], confirmed: true).project

    refused = call_tool(:update_project, user: @member, project: agent_project.slug, artifact_retention_days: 7)
    assert refused.error?
    answer = call_tool(:update_project, user: @admin, project: agent_project.slug, artifact_retention_days: 7)
    assert_not answer.error?, answer.text
    assert_equal 7, agent_project.reload.artifact_retention_days
    assert_equal 7, answer.json.dig("project", "artifact_retention_days")

    bad = call_tool(:update_project, user: @admin, project: agent_project.slug, artifact_retention_days: 3651)
    assert_equal "Not saved: Artifact retention days must be in 1..3650.", bad.text
    other = call_tool(:update_project, user: @admin, project: "shop", artifact_retention_days: 7)
    assert_equal "Not saved: Artifact retention days is a setting of the Agent Project only.", other.text
    assert_equal 90, @shop.reload.artifact_retention_days
  end

  test "update_project won't save a description over 1000 characters" do
    answer = call_tool(:update_project, user: @admin, project: "shop", description: "a" * 1001)

    assert answer.error?
    assert_equal "Not saved: Description is too long (maximum is 1000 characters).", answer.text
  end

  test "create_project won't make a second Project of a slug" do
    answer = call_tool(:create_project, user: @admin, name: "SHOP")

    assert answer.error?
    assert_equal "Not saved: Name gives the slug shop, which another of this Organization's Projects has.", answer.text
    assert_equal 1, @acme.projects.count
  end

  test "create_project won't make a Project whose name gives no slug" do
    [ "日本語", "Проект", "!!!" ].each do |name|
      answer = call_tool(:create_project, user: @admin, name: name)

      assert answer.error?, name
      assert_equal "Not saved: Name needs Latin letters or digits, since the Project's slug is made from them.", answer.text
    end
    assert_equal 1, @acme.projects.count
  end

  test "create_project won't make a Project whose slug is a page's" do
    answer = call_tool(:create_project, user: @admin, name: "New")

    assert answer.error?
    assert_equal "Not saved: Name gives the slug new, which is the New Project page's address.", answer.text
    assert_equal 1, @acme.projects.count
  end

  test "get_project_setup gives the DSN, Log ingest URL and key, and curl as the Project and Logs pages do" do
    second = @shop.project_keys.create!

    answer = call_tool(:get_project_setup, user: @member, project: "shop")

    assert_not answer.error?, answer.text
    setup = answer.json
    assert_equal "http://#{@key.public_key}@console.test:4000/#{@shop.id}", setup["dsn"]
    logs_url = "http://console.test:4000/api/logs"
    assert_equal({ "url" => logs_url, "key" => @key.public_key }, setup["logs"])
    assert_equal <<~CURL.chomp, setup["curl"]
      curl -X POST '#{logs_url}' \\
        -H 'Authorization: Bearer #{@key.public_key}' \\
        -H 'Content-Type: application/json' \\
        -d '{"message": "Hello from curl", "level": "info", "service": "api"}'
    CURL
    assert_equal [ @key.id, second.id ], setup["keys"].map { |key| key["id"] }
    assert_not setup["keys"].first.key?("secret_key")
    assert_equal "http://console.test/acme/projects/shop", answer.link
  end

  test "get_project_setup follows the Ingest URL setting before PUBLIC_INGEST_URL" do
    ENV["PUBLIC_INGEST_URL"] = "https://ingest.example.com/"
    InstanceSetting.current.update!(ingest_url: "https://198.51.100.92:4443")

    setup = call_tool(:get_project_setup, user: @member, project: "shop").json

    assert_equal "https://#{@key.public_key}@198.51.100.92:4443/#{@key.project_id}", setup["dsn"]
    assert_equal "https://198.51.100.92:4443/api/logs", setup.dig("logs", "url")
  ensure
    ENV.delete("PUBLIC_INGEST_URL")
  end

  test "get_project_setup follows PUBLIC_INGEST_URL, and says when a Project has no key" do
    ENV["PUBLIC_INGEST_URL"] = "https://ingest.example.com/"
    @key.destroy!

    setup = call_tool(:get_project_setup, user: @member, project: "shop").json

    assert_nil setup["dsn"]
    assert_equal({ "url" => "https://ingest.example.com/api/logs", "key" => nil }, setup["logs"])
    assert_nil setup["curl"]
    assert_equal "This Project has no key. create_key makes one.", setup["note"]
  ensure
    ENV.delete("PUBLIC_INGEST_URL")
  end

  test "an admin's create_key gives the Project another key; a member's is refused" do
    refused = call_tool(:create_key, user: @member, project: "shop")
    assert refused.error?
    assert_equal "Only an Organization admin can make a Project's keys.", refused.text
    assert_equal 1, @shop.project_keys.count

    answer = call_tool(:create_key, user: @admin, project: "shop")
    assert_not answer.error?, answer.text
    made = @shop.project_keys.order(:id).last
    assert_equal made.id, answer.json.dig("key", "id")
    assert_equal "http://console.test/acme/projects/shop", answer.link
  end

  test "an admin's create_key makes the Agent Project's one key; a second and a member's are refused" do
    agent_project = create(:project, organization: @acme, name: "Agent sessions", slug: "agent-sessions", agent: true)

    refused = call_tool(:create_key, user: @member, project: "agent-sessions")
    assert_equal "Only an Organization admin can make a Project's keys.", refused.text

    made = call_tool(:create_key, user: @admin, project: "agent-sessions")
    assert_not made.error?, made.text
    assert_equal agent_project.project_keys.sole.id, made.json.dig("key", "id")
    assert_nil made.json.dig("key", "dsn"), "the key sends no Events, so it has no DSN"

    second = call_tool(:create_key, user: @admin, project: "agent-sessions")
    assert second.error?
    assert_equal "Not saved: #{ProjectKey::ONE_AGENT_KEY}.", second.text
    assert_equal 1, agent_project.project_keys.count
  end

  test "an admin's rotate_key and delete_key work on the Agent Project's key; a member's are refused" do
    key = create(:project, organization: @acme, name: "Agent sessions", slug: "agent-sessions", agent: true).project_keys.create!
    old = key.public_key

    assert_equal "Only an Organization admin can rotate a Project's keys.",
      call_tool(:rotate_key, user: @member, project: "agent-sessions", key: key.id).text
    assert_equal "Only an Organization admin can delete a Project's keys.",
      call_tool(:delete_key, user: @member, project: "agent-sessions", key: key.id).text

    assert_not call_tool(:rotate_key, user: @admin, project: "agent-sessions", key: key.id).error?
    assert_not_equal old, key.reload.public_key
    assert_equal "Deleted key #{key.id} of agent-sessions.", call_tool(:delete_key, user: @admin, project: "agent-sessions", key: key.id).body
  end

  test "get_project_setup gives the Agent Project's key with what it is for, and no DSN or JSON Log route it would be refused on" do
    agent_project = create(:project, organization: @acme, name: "Agent sessions", slug: "agent-sessions", agent: true)

    setup = call_tool(:get_project_setup, user: @member, project: "agent-sessions").json
    assert_equal [], setup["keys"]
    assert_equal "#{ProjectKey::AGENT_PROJECT} This Project has no key. create_key makes one.", setup["note"]

    key = agent_project.project_keys.create!
    setup = call_tool(:get_project_setup, user: @member, project: "agent-sessions").json
    assert_equal({ "id" => key.id, "public_key" => key.public_key, "dsn" => nil, "created_at" => key.created_at.iso8601 },
      setup["keys"].sole)
    assert_nil setup["dsn"]
    assert_nil setup["logs"]
    assert_nil setup["curl"]
    assert_equal ProjectKey::AGENT_PROJECT, setup["note"]
  end

  test "an admin's rotate_key gives the key new values; a member's is refused" do
    old = @key.public_key

    refused = call_tool(:rotate_key, user: @member, project: "shop", key: @key.id)
    assert refused.error?
    assert_equal "Only an Organization admin can rotate a Project's keys.", refused.text
    assert_equal old, @key.reload.public_key

    answer = call_tool(:rotate_key, user: @admin, project: "shop", key: @key.id)
    assert_not answer.error?, answer.text
    assert_not_equal old, @key.reload.public_key
    assert_equal @key.public_key, answer.json.dig("key", "public_key")
    assert_match "no longer send", answer.json["note"]
  end

  test "an admin's delete_key deletes it; a member's is refused" do
    refused = call_tool(:delete_key, user: @member, project: "shop", key: @key.id)
    assert_equal "Only an Organization admin can delete a Project's keys.", refused.text
    assert ProjectKey.exists?(@key.id)

    answer = call_tool(:delete_key, user: @admin, project: "shop", key: @key.id)
    assert_equal "Deleted key #{@key.id} of shop.", answer.body
    assert_not ProjectKey.exists?(@key.id)
  end

  test "another Project's key is not found" do
    theirs = create(:project, organization: @acme, slug: "web").project_keys.create!

    answer = call_tool(:rotate_key, user: @admin, project: "shop", key: theirs.id)

    assert answer.error?
    assert_equal "No such key. get_project_setup lists them.", answer.text
  end

  test "rotate_key and delete_key are marked destructive" do
    [ McpTools::RotateKey, McpTools::DeleteKey ].each do |tool|
      assert tool.annotations_value.destructive_hint, tool.name_value
    end
  end

  test "list_members lists the Organization's members by name with their roles, linking to its Members page" do
    create(:organization_user, organization: @acme, user: create(:user, name: "Zed")).discard!

    answer = call_tool(:list_members, user: @member)

    assert_equal [ { "name" => "Ada", "email" => "ada@example.com", "role" => "admin" },
                   { "name" => "Bob", "email" => "bob@example.com", "role" => "member" } ], answer.json["members"]
    assert_equal "http://console.test/acme/settings/organization_users", answer.link
  end

  test "list_members gives an admin each member's live CLI sign-ins with their versions, and a member none" do
    InstanceSetting.current.update!(console_url: "https://console.example.com")
    signed_in(@member, Oauth::Client.first_party, client_version: "v0.34.4", last_used_at: Time.utc(2026, 12, 20, 10))
    claude_code = Oauth::Client.create!(kind: "dcr", client_id: "claude-code", name: "Claude Code",
                                        redirect_uris: [ "http://localhost:4567/callback" ])
    signed_in(@member, claude_code, client_version: "v0.30.0")

    answer = call_tool(:list_members, user: @admin)

    assert_equal({ "Ada" => [], "Bob" => [ { "version" => "v0.34.4", "last_used_at" => "2026-12-20T10:00:00Z" } ] },
                 answer.json["members"].to_h { |member| [ member["name"], member["cli_sign_ins"] ] })
    assert(call_tool(:list_members, user: @member).json["members"].none? { |member| member.key?("cli_sign_ins") })
  end

  test "an admin's invite_member invites someone new, emails them, and answers their invite link" do
    answer = nil
    assert_enqueued_emails 1 do
      answer = call_tool(:invite_member, user: @admin, email: "grace@example.com", name: "Grace")
    end

    assert_not answer.error?, answer.text
    json = answer.json
    link = json.delete("invite_link")
    assert_equal({ "organization" => "acme", "member" => { "name" => "Grace", "email" => "grace@example.com", "role" => "member" },
                   "outcome" => "invited", "emailed" => true }, json)
    assert_match %r{\Ahttp://console\.test/invites/[^?]+\?org=acme\z}, link
    assert_equal "http://console.test/acme/settings/organization_users", answer.link
  end

  test "invite_member answers the invite link of someone still Invited, and none for someone with a password" do
    call_tool(:invite_member, user: @admin, email: "grace@example.com")

    answer = call_tool(:invite_member, user: @admin, email: "grace@example.com")
    assert_not answer.error?, answer.text
    assert_equal "already_invited", answer.json["outcome"]
    assert_not answer.json["emailed"]
    assert_match %r{\Ahttp://console\.test/invites/}, answer.json["invite_link"]

    create(:user, email: "lin@example.com")
    answer = call_tool(:invite_member, user: @admin, email: "lin@example.com")
    assert_equal "added", answer.json["outcome"]
    assert_not answer.json.key?("invite_link")
  end

  test "invite_member says why someone wasn't invited" do
    answer = call_tool(:invite_member, user: @admin, email: "bob@example.com")

    assert answer.error?
    assert_equal "Not invited: User is already a member of this organization.", answer.text
  end

  test "a member's invite_member is refused" do
    answer = nil
    assert_no_difference "User.count" do
      answer = call_tool(:invite_member, user: @member, email: "grace@example.com")
    end

    assert answer.error?
    assert_equal "Only an Organization admin can invite members.", answer.text
  end

  private

  def signed_in(user, client, **columns)
    grant = Oauth::Grant.create!(user: user, client: client, organization: @acme, scopes: [ "mcp" ],
                                 resources: [ "https://console.example.com/mcp" ], approved_via: "browser",
                                 approved_at: Time.current, **columns)
    Oauth::Token.issue_pair!(grant: grant, resource: "https://console.example.com/mcp")
  end
end
