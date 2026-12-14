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
    @cleared = Hash.new { |hash, key| hash[key] = [] }
    [ ACME, BETA ].each do |url|
      stub_request(:put, url + PATH).with { |r| @sent[url] << JSON.parse(r.body)["token"] }
        .to_return(status: 200, headers: { "Content-Type" => "application/json" }, body: { set_at: "x" }.to_json)
      stub_request(:delete, url + PATH).to_return do |request|
        @cleared[url] << user_of(request)
        ok
      end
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
    delivered = member_of(@acme)
    DevEnvironmentSignInDefaultJob.perform_now
    WebMock.reset_executed_requests!
    travel 1.day
    in_its_put = member_of(@acme)
    ApiToken.issue_sign_in!(user: in_its_put, organization: @acme)
    create(:user, invited: true).tap { |invited| create(:organization_user, organization: @acme, user: invited) }
    @beta.update!(require_two_factor: true)
    member_of(@beta)

    assert_queries_count(1) { DevEnvironmentSignInDefaultJob.perform_now }
    assert_not_requested :put, %r{#{PATH}\z}
    assert ApiToken.sign_ins.exists?(user: delivered)
  end

  test "a token that Console made but did not send, for a stop before the end of its PUT, is replaced after 15 minutes" do
    user = member_of(@acme)
    undelivered, = ApiToken.issue_sign_in!(user: user, organization: @acme)

    travel 14.minutes
    DevEnvironmentSignInDefaultJob.perform_now
    assert_empty @sent[ACME]

    travel 2.minutes
    DevEnvironmentSignInDefaultJob.perform_now
    token = ApiToken.sign_ins.sole
    assert_not_equal undelivered, token
    assert_equal [ token ], @sent[ACME].map { |secret| ApiToken.find_by_secret(secret) }

    travel 1.day
    DevEnvironmentSignInDefaultJob.perform_now
    assert_equal [ token ], ApiToken.sign_ins.to_a
    assert_equal 1, @sent[ACME].size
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

  test "finds the token by user and by Organization: another member's token, or a token in another Organization, is not one" do
    has_one = member_of(@acme)
    ApiToken.issue_sign_in!(user: has_one, organization: @acme)
    other = member_of(@acme)
    in_beta = member_of(@beta)
    create(:organization_user, organization: @acme, user: in_beta)
    ApiToken.issue_sign_in!(user: in_beta, organization: @beta)

    DevEnvironmentSignInDefaultJob.perform_now

    expected = [ [ has_one, @acme ], [ in_beta, @beta ], [ other, @acme ], [ in_beta, @acme ] ]
    assert_equal expected.map { |user, org| [ user.id, org.id ] }.sort,
                 ApiToken.sign_ins.pluck(:user_id, :organization_id).sort
    assert_equal 2, @sent[ACME].size
    assert_empty @sent[BETA]
  end

  test "skips a person who was only invited, and a member without the two-factor that the Organization requires" do
    invited = create(:user, invited: true)
    create(:organization_user, organization: @acme, user: invited)
    @beta.update!(require_two_factor: true)
    without = member_of(@beta)
    with_app = member_of(@beta)
    with_app.update!(authenticator_confirmed_at: Time.current)
    with_passkey = member_of(@beta)
    with_passkey.passkeys.create!(credential_id: "a", public_key: "public key", name: "MacBook", host: "localhost")

    DevEnvironmentSignInDefaultJob.perform_now

    assert_equal [ with_app, with_passkey ].sort_by(&:id), ApiToken.sign_ins.map(&:user).sort_by(&:id)
    assert_not ApiToken.exists?(user: [ invited, without ])
  end

  test "a 4xx refusal skips only its member, and the other members of the Organization still get the sign-in" do
    refused = member_of(@acme)
    others = [ member_of(@acme), member_of(@acme) ]
    stub_request(:put, ACME + PATH).to_return do |request|
      if user_of(request) == refused
        { status: 403, headers: { "Content-Type" => "application/json" }, body: { error: "no" }.to_json }
      else
        { status: 200, headers: { "Content-Type" => "application/json" }, body: "{}" }
      end
    end

    DevEnvironmentSignInDefaultJob.perform_now

    assert_not ApiToken.exists?(user: refused)
    others.each { |user| assert ApiToken.sign_ins.exists?(user: user, organization: @acme) }
    assert_not_requested :delete, ACME + PATH
  end

  test "a 5xx refusal skips the Organization for this run" do
    2.times { member_of(@acme) }
    stub_request(:put, ACME + PATH).to_return(status: 503, headers: { "Content-Type" => "application/json" }, body: "{}")

    DevEnvironmentSignInDefaultJob.perform_now

    assert_requested :put, ACME + PATH, times: 1
    assert_empty ApiToken.all
  end

  test "an Off after the query keeps the off choice, and makes no token" do
    user = member_of(@acme)
    queried = OrganizationUser.where(id: OrganizationUser.due_dev_environment_sign_in.ids)
    @acme.organization_users.find_by!(user: user).update!(dev_environment_sign_in_off_at: 1.minute.ago)

    OrganizationUser.stub(:due_dev_environment_sign_in, queried) { DevEnvironmentSignInDefaultJob.perform_now }

    assert_empty ApiToken.all
    assert_not_nil @acme.organization_users.find_by!(user: user).dev_environment_sign_in_off_at
    assert_not_requested :put, %r{#{PATH}\z}
  end

  test "a PUT that times out or ends in a 5xx may have stored the token: Console revokes it and clears the Dispatcher's copy" do
    held = {}
    2.times { member_of(@acme) }
    member_of(@beta)
    { ACME => -> { raise Net::ReadTimeout }, BETA => -> { { status: 503, body: "{}" } } }.each do |url, failure|
      stub_request(:put, url + PATH).to_return do |request|
        held[[ url, user_of(request) ]] = JSON.parse(request.body)["token"]
        failure.call
      end
      stub_request(:delete, url + PATH).to_return do |request|
        held.delete([ url, user_of(request) ])
        ok
      end
    end

    DevEnvironmentSignInDefaultJob.perform_now

    assert_empty ApiToken.all
    assert_empty held
    assert_requested :put, ACME + PATH, times: 1
  end

  test "a clear that fails after a PUT that timed out keeps the PUT's error, so the job skips the Organization" do
    2.times { member_of(@acme) }
    stub_request(:put, ACME + PATH).to_timeout
    stub_request(:delete, ACME + PATH).to_return(status: 503, headers: { "Content-Type" => "application/json" }, body: "{}")

    DevEnvironmentSignInDefaultJob.perform_now

    assert_requested :put, ACME + PATH, times: 1
    assert_requested :delete, ACME + PATH, times: 1
    assert_empty ApiToken.all
  end

  test "an Off and an On of the person while the job's PUT runs: the Dispatcher keeps the token of the person's On" do
    user = member_of(@acme)
    held = nil
    raced = false
    stub_request(:put, ACME + PATH).to_return do |request|
      held = JSON.parse(request.body)["token"]
      unless raced
        raced = true
        DevEnvironmentSignIn.new(user: user, organization: @acme).turn_off
        DevEnvironmentSignIn.new(user: user, organization: @acme).turn_on
      end
      ok
    end
    stub_request(:delete, ACME + PATH).to_return do
      held = nil
      ok
    end

    2.times { DevEnvironmentSignInDefaultJob.perform_now }

    assert_equal ApiToken.sign_ins.sole, ApiToken.find_by_secret(held.to_s)
  end

  test "a sign-in that loaded the old Dispatcher URL before a change sends nothing that stays live there" do
    user = member_of(@acme)
    loaded = Organization.find(@acme.id)
    moved = "http://10.100.0.9:8080"
    stub_request(:put, moved + PATH).with { |r| @sent[moved] << JSON.parse(r.body)["token"] }.to_return { ok }
    Organization.save_dispatcher_urls([ { slug: "acme", dispatcher_url: moved } ])

    DevEnvironmentSignIn.new(user: user, organization: loaded).turn_on_by_default
    assert_equal 1, @sent[ACME].size
    assert_empty ApiToken.sign_ins, "the old Dispatcher must not keep a live sign-in token"
    assert_equal [ user ], @cleared[ACME]

    DevEnvironmentSignInDefaultJob.perform_now
    assert_equal ApiToken.sign_ins.sole, ApiToken.find_by_secret(@sent[moved].sole)
  end

  test "an Off or a revoke while the Dispatcher takes the token clears the Dispatcher's copy" do
    off = member_of(@acme)
    revoked = member_of(@acme)
    stub_request(:put, ACME + PATH).to_return do |request|
      user = user_of(request)
      @acme.organization_users.find_by!(user: off).update!(dev_environment_sign_in_off_at: Time.current) if user == off
      ApiToken.sign_ins.where(user: user).destroy_all
      { status: 200, headers: { "Content-Type" => "application/json" }, body: "{}" }
    end
    cleared = []
    stub_request(:delete, ACME + PATH).to_return do |request|
      cleared << user_of(request)
      { status: 200, headers: { "Content-Type" => "application/json" }, body: "{}" }
    end

    DevEnvironmentSignInDefaultJob.perform_now

    assert_empty ApiToken.all
    assert_equal [ off, revoked ].sort_by(&:id), cleared.sort_by(&:id)
    assert_not_nil @acme.organization_users.find_by!(user: off).dev_environment_sign_in_off_at
    assert_nil @acme.organization_users.find_by!(user: revoked).dev_environment_sign_in_off_at
  end

  private

  def ok
    { status: 200, headers: { "Content-Type" => "application/json" }, body: "{}" }
  end

  def user_of(request)
    Oauth::ConsoleToken.find_live(request.headers["Authorization"].to_s.delete_prefix("Bearer ")).user
  end

  def member_of(organization, role: :member)
    user = create(:user)
    create(:organization_user, organization: organization, user: user, role: role)
    user
  end
end
