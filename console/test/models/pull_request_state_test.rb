# frozen_string_literal: true

require "test_helper"

# The state of each PR of an Agent Project's Review records, and the forge
# tokens of the Agent Project with which PullRequestStatesJob reads them.
class PullRequestStateTest < ActiveSupport::TestCase
  PR = "https://bitbucket.org/acme/shop/pull-requests/7"

  setup do
    @project = create(:project, agent: true)
  end

  test "a PR has one row, whatever the case of its URL and a / at its end" do
    @project.pull_request_states.create!(url: PullRequestState.url_key(PR), state: "open")

    assert_equal "open", PullRequestState.answer(@project, " https://BitBucket.org/Acme/Shop/pull-requests/7/ ")["state"]
    assert_raises(ActiveRecord::RecordNotUnique) { @project.pull_request_states.create!(url: PullRequestState.url_key("#{PR}/")) }
  end

  test "the answer of a PR gives its state, its target branch, its merge commit and its times, and nil for a PR with no row" do
    @project.pull_request_states.create!(url: PullRequestState.url_key(PR), state: "merged", base: "main", merge_commit: "a" * 40,
      closed_at: Time.utc(2026, 11, 30, 10), checked_at: Time.utc(2026, 12, 1, 9))

    assert_equal({ "state" => "merged", "base" => "main", "merge_commit" => "a" * 40, "closed_at" => "2026-11-30T10:00:00Z",
                   "checked_at" => "2026-12-01T09:00:00Z", "error" => nil }, PullRequestState.answer(@project, PR))
    assert_nil PullRequestState.answer(@project, "https://github.com/acme/shop/pull/1")
    assert_nil PullRequestState.answer(@project, "")
  end

  test "a state is open, merged or closed, or none before the first good read" do
    assert_not @project.pull_request_states.build(url: PR, state: "declined").valid?
    assert @project.pull_request_states.build(url: PR, state: nil, error: "Bitbucket answered 404").valid?
  end

  test "the forge tokens are kept encrypted, and read back as typed" do
    @project.update!(bitbucket_token: " bb-token ", bitbucket_email: " ada@acme.test ", github_token: "gh-token")

    stored = Project.connection.select_one("SELECT bitbucket_token, github_token FROM projects WHERE id = #{@project.id}")
    assert_not_includes stored["bitbucket_token"], "bb-token"
    assert_not_includes stored["github_token"], "gh-token"
    @project.reload
    assert_equal [ "bb-token", "ada@acme.test", "gh-token" ], [ @project.bitbucket_token, @project.bitbucket_email, @project.github_token ]
    assert_not_includes @project.inspect, "bb-token"
  end

  test "a token encrypted under another SECRET_KEY_BASE is saved but unreadable" do
    other_key = ActiveRecord::Encryption::DerivedSecretKeyProvider.new("another secret")
    ActiveRecord::Encryption.with_encryption_context(key_provider: other_key) { @project.update!(github_token: "gh-token") }

    project = Project.find(@project.id)
    assert_equal :unreadable, project.forge_token_status(:github_token)
    assert_nil project.readable_forge_token(:github_token)
    assert_equal :none, project.forge_token_status(:bitbucket_token)
  end
end
