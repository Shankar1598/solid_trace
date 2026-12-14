# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class DevEnvironmentSignInDefaultJobTest < ActiveSupport::TestCase
  ACME = "http://10.100.0.3:8080"
  BETA = "http://10.100.0.4:8080"
  PATH = "/api/v1/me/sign-in-token"

  setup do
    @acme = create(:organization, slug: "acme", dispatcher_url: ACME)
    @beta = create(:organization, slug: "beta", dispatcher_url: BETA)
    @sent = Hash.new { |hash, key| hash[key] = [] }
    [ ACME, BETA ].each do |url|
      stub_request(:put, url + PATH).with { |r| @sent[url] << JSON.parse(r.body)["token"] }
        .to_return(status: 200, headers: { "Content-Type" => "application/json" }, body: { set_at: "x" }.to_json)
    end
  end

  test "turns the sign-in on for each member and Admin with none, and sends the Dispatcher each token" do
    member = member_of(@acme, role: :member)
    admin = member_of(@acme, role: :admin)

    DevEnvironmentSignInDefaultJob.perform_now

    [ member, admin ].each do |user|
      token = ApiToken.sign_ins.find_by!(user: user, organization: @acme)
      assert_includes @sent[ACME].map { |secret| ApiToken.find_by_secret(secret) }, token
    end
    assert_equal 2, @sent[ACME].size
  end

  test "skips a member who turned it off, a member who left, an Organization with no Dispatcher and a member with a token" do
    off = member_of(@acme)
    @acme.organization_users.find_by!(user: off).update!(dev_environment_sign_in_off_at: 1.day.ago)
    left = member_of(@acme)
    @acme.organization_users.find_by!(user: left).discard!
    no_dispatcher = create(:organization, slug: "nodispatcher")
    member_of(no_dispatcher)
    has_one = member_of(@acme)
    token, = ApiToken.issue_sign_in!(user: has_one, organization: @acme)

    DevEnvironmentSignInDefaultJob.perform_now

    assert_equal [ token ], ApiToken.all.to_a
    assert_not_requested :put, %r{#{PATH}\z}
  end

  test "a run with no member to turn on is one query and calls no Dispatcher" do
    user = member_of(@acme)
    ApiToken.issue_sign_in!(user: user, organization: @acme)

    assert_queries_count(1) { DevEnvironmentSignInDefaultJob.perform_now }
    assert_not_requested :put, %r{#{PATH}\z}
  end

  test "a Dispatcher that is down skips its Organization for this run only, and the others go on" do
    stub_request(:put, BETA + PATH).to_timeout
    beta_members = [ member_of(@beta), member_of(@beta) ]
    acme_member = member_of(@acme)

    DevEnvironmentSignInDefaultJob.perform_now

    assert_requested :put, BETA + PATH, times: 1
    assert ApiToken.sign_ins.exists?(user: acme_member, organization: @acme)
    assert_not ApiToken.sign_ins.exists?(organization: @beta)

    stub_request(:put, BETA + PATH).to_return(status: 200, headers: { "Content-Type" => "application/json" }, body: "{}")
    DevEnvironmentSignInDefaultJob.perform_now

    beta_members.each { |user| assert ApiToken.sign_ins.exists?(user: user, organization: @beta) }
  end

  test "a member whose sign-in fails does not stop the others" do
    first = member_of(@acme)
    second = member_of(@acme)
    issue = ApiToken.method(:issue_sign_in!)
    failing = lambda do |user:, organization:|
      raise ActiveRecord::RecordInvalid if user == first

      issue.call(user: user, organization: organization)
    end

    ApiToken.stub(:issue_sign_in!, failing) { DevEnvironmentSignInDefaultJob.perform_now }

    assert_not ApiToken.sign_ins.exists?(user: first)
    assert ApiToken.sign_ins.exists?(user: second)
  end

  private

  def member_of(organization, role: :member)
    user = create(:user)
    create(:organization_user, organization: organization, user: user, role: role)
    user
  end
end
