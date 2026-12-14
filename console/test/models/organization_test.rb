# frozen_string_literal: true

require "test_helper"

class OrganizationTest < ActiveSupport::TestCase
  test "the Monitor status Integration is a Slack, PagerDuty or email Integration of the Organization" do
    organization = create(:organization)
    slack = organization.integrations.create!(provider: "slack", settings: { "webhook_url" => "https://hooks.slack.com/x" })
    factory = organization.integrations.create!(provider: "factory")
    foreign = create(:organization).integrations.create!(provider: "email", settings: { "recipients" => "a@b.c" })

    assert organization.update(monitor_status_integration: slack)
    assert_not organization.update(monitor_status_integration_id: factory.id)
    assert_includes organization.errors[:monitor_status_integration], "must be a Slack, PagerDuty or email Integration of this Organization"
    assert_not organization.update(monitor_status_integration_id: foreign.id)
    assert_not organization.update(monitor_status_integration_id: "0"), "an id that casts to 0 names no Integration"
    assert_not organization.update(monitor_status_integration_id: "abc")
    assert_equal [ slack ], organization.monitor_status_integration_options.to_a
  end

  test "deleting the Monitor status Integration sets the setting to none" do
    organization = create(:organization)
    slack = organization.integrations.create!(provider: "slack", settings: { "webhook_url" => "https://hooks.slack.com/x" })
    organization.update!(monitor_status_integration: slack)

    slack.destroy!

    assert_nil organization.reload.monitor_status_integration_id
  end

  test "has projects" do
    organization = create(:organization)
    project = create(:project, organization: organization)

    assert_includes organization.projects, project
  end

  test "has users through organization_users" do
    organization = create(:organization)
    user = create(:user)

    organization.users << user

    assert_includes organization.users, user
  end

  test "validates name and slug" do
    org = Organization.new(name: "", slug: "")
    assert_not org.valid?
    assert_includes org.errors[:name], "can't be blank"
    assert_includes org.errors[:slug], "can't be blank"

    org.slug = "invalid slug"
    assert_not org.valid?
    assert_includes org.errors[:slug], "only allows lowercase letters, numbers, and hyphens"

    create(:organization, slug: "existing")
    org.slug = "existing"
    assert_not org.valid?
    assert_includes org.errors[:slug], "has already been taken"
  end

  test "made for a user, with them as its admin and a slug from its name" do
    user = create(:user)

    organization = Organization.make_for(user, name: "  Acme Corp ")

    assert organization.persisted?
    assert_equal "Acme Corp", organization.name
    assert_equal "acme-corp", organization.slug
    assert organization.organization_users.find_by!(user: user).admin?
  end

  test "a taken slug gets a number" do
    create(:organization, slug: "acme")

    assert_equal "acme-2", Organization.make_for(create(:user), name: "Acme").slug
    assert_equal "acme-3", Organization.make_for(create(:user), name: "ACME").slug
  end

  test "a slug a top-level page uses gets a number" do
    user = create(:user)

    assert_equal "passwords-2", Organization.make_for(user, name: "Passwords").slug
    assert_equal "login-2", Organization.make_for(user, name: "Login").slug
    assert_equal "organizations-2", Organization.make_for(user, name: "Organizations").slug
  end

  test "a name with no Latin letters or digits gets the slug organization" do
    assert_equal "organization", Organization.make_for(create(:user), name: "日本語").slug
  end

  test "an underscore in the name becomes a hyphen in the slug" do
    assert_equal "acme-ops", Organization.make_for(create(:user), name: "acme_ops").slug
  end

  test "a blank name isn't saved, and makes no membership" do
    assert_no_difference -> { OrganizationUser.count } do
      organization = Organization.make_for(create(:user), name: "  ")

      assert_not organization.persisted?
      assert_includes organization.errors[:name], "can't be blank"
    end
  end

  test "the Dispatcher URLs are blank until saved, drop a trailing slash, and blank saves as none" do
    organization = create(:organization)
    assert_equal [ nil, nil ], [ organization.dispatcher_url, organization.dispatcher_webhook_url ]

    organization.update!(dispatcher_url: " http://10.0.0.5:8080/ ", dispatcher_webhook_url: "https://factory.example.com/hooks/")
    assert_equal [ "http://10.0.0.5:8080", "https://factory.example.com/hooks" ],
      [ organization.reload.dispatcher_url, organization.dispatcher_webhook_url ]

    organization.update!(dispatcher_url: "", dispatcher_webhook_url: "  ")
    assert_equal [ nil, nil ], [ organization.reload.dispatcher_url, organization.dispatcher_webhook_url ]
  end

  test "a Dispatcher URL is http(s) and a host, with a port and a path if needed, and no user, query or fragment" do
    {
      dispatcher_url: "must be http:// or https:// and a host, with a port and a path if needed, like http://10.0.0.5:8080",
      dispatcher_webhook_url: "must be http:// or https:// and a host, with a port and a path if needed, like " \
                              "https://factory.example.com",
    }.each do |attribute, message|
      [ "10.0.0.5:8080", "ftp://10.0.0.5", "http://", "http://user:pass@10.0.0.5", "http://10.0.0.5?x=1",
        "http://10.0.0.5#top", "http://exa mple.com" ].each do |url|
        organization = build(:organization, attribute => url)
        assert_not organization.valid?, "#{attribute} #{url}"
        assert_equal [ message ], organization.errors[attribute], "#{attribute} #{url}"
      end
      [ "http://10.0.0.5:7610", "https://factory.example.com/dispatcher", "http://[::1]:7600" ].each do |url|
        assert build(:organization, attribute => url).valid?, "#{attribute} #{url}"
      end
    end
  end

  test "a slug given twice is an error, and no Organization is saved" do
    acme = create(:organization, slug: "acme")
    beta = create(:organization, slug: "beta")

    change = Organization.save_dispatcher_urls([ { slug: "beta", dispatcher_url: "http://10.0.0.6:7600" },
                                                 { slug: "acme", dispatcher_url: "http://10.0.0.5:7600" },
                                                 { slug: "acme", dispatcher_url: "http://10.0.0.7:7600" } ])

    assert_not change.saved?
    assert_equal({ "acme.slug" => [ "is in the list more than once" ] }, change.problems)
    assert_equal [ nil, nil ], [ acme.reload.dispatcher_url, beta.reload.dispatcher_url ]
  end

  test "a new Dispatcher URL revokes the sign-in tokens of the Organization, and keeps those of the others" do
    acme = create(:organization, slug: "acme", dispatcher_url: "http://10.0.0.5:7600")
    beta = create(:organization, slug: "beta", dispatcher_url: "http://10.0.0.6:7600")
    user = create(:user)
    [ acme, beta ].each { |org| create(:organization_user, user: user, organization: org) }
    moved, = ApiToken.issue_sign_in!(user: user, organization: acme)
    kept, = ApiToken.issue_sign_in!(user: user, organization: beta)

    change = Organization.save_dispatcher_urls([ { slug: "acme", dispatcher_url: "http://10.0.0.7:7600" },
                                                 { slug: "beta", dispatcher_url: "http://10.0.0.6:7600" } ])

    assert change.saved?
    assert_not ApiToken.exists?(moved.id), "the old Dispatcher must not keep a live sign-in token"
    assert ApiToken.exists?(kept.id)
    assert_nil OrganizationUser.find_by(user: user, organization: acme).dev_environment_sign_in_off_at
  end
end
