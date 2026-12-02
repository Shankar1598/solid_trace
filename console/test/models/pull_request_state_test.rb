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

  test "the answer of a PR gives its title, its state, its target branch, its merge commit and its times, and nil for a PR with no row" do
    @project.pull_request_states.create!(url: PullRequestState.url_key(PR), title: "Fix the cart", state: "merged", base: "main", merge_commit: "a" * 40,
      closed_at: Time.utc(2026, 11, 30, 10), checked_at: Time.utc(2026, 12, 1, 9))

    assert_equal({ "title" => "Fix the cart", "state" => "merged", "base" => "main", "merge_commit" => "a" * 40, "closed_at" => "2026-11-30T10:00:00Z",
                   "checked_at" => "2026-12-01T09:00:00Z", "error" => nil, "after_review" => nil }, PullRequestState.answer(@project, PR))
    assert_nil PullRequestState.answer(@project, "https://github.com/acme/shop/pull/1")
    assert_nil PullRequestState.answer(@project, "")
  end

  test "the answer gives after_review as the job wrote it" do
    after_review = { "status" => "known", "reviewed_head" => "b" * 40,
                     "commits" => [ { "hash" => "c" * 40, "at" => "2026-12-01T08:00:00Z", "subject" => "Fix the list" } ] }
    @project.pull_request_states.create!(url: PullRequestState.url_key(PR), state: "open", after_review: after_review)

    assert_equal after_review, PullRequestState.answer(@project, PR)["after_review"]
  end

  # After the review

  def commit(sha, at: Time.utc(2026, 12, 1, 8), subject: "A change", parents: [ "0" * 40 ])
    Forge::Commit.new(sha: sha, at: at, subject: subject, parents: parents)
  end

  test "the reviewed head is the head of the run with the latest start, of the runs that have a head" do
    record = { "reviews" => [
      { "start" => "2026-12-01T09:00:00Z", "head" => "a" * 40 },
      { "start" => "2026-12-01T11:00:00.5Z", "head" => "b" * 40 },
      { "start" => "2026-12-01T12:00:00Z", "head" => nil },
      { "start" => "2026-12-01T13:00:00Z" },
      { "start" => "2026-12-01T10:00:00Z", "head" => "c" * 40 }
    ] }

    assert_equal "b" * 40, PullRequestState.reviewed_head(record)
    assert_nil PullRequestState.reviewed_head({ "reviews" => [ { "start" => "2026-12-01T09:00:00Z", "head" => nil } ] })
    assert_nil PullRequestState.reviewed_head({})
    assert_nil PullRequestState.reviewed_head(nil)
  end

  test "the commits after the reviewed head are known, oldest first, with no merge commit" do
    commits = [
      commit("a" * 40, subject: "Before the review"),
      commit("b" * 40, subject: "Reviewed"),
      commit("c" * 40, at: Time.utc(2026, 12, 1, 9, 30), subject: "Fix the list"),
      commit("d" * 40, subject: "Merge main", parents: [ "c" * 40, "9" * 40 ]),
      commit("e" * 40, at: Time.parse("2026-12-01T12:00:00+02:00"), subject: "Fix the page"),
      commit("f" * 40, subject: "The PR's merge commit")
    ]

    after = PullRequestState.after_review("b" * 12, commits, merge_commit: "f" * 40)

    assert_equal({ "status" => "known", "reviewed_head" => "b" * 12, "commits" => [
      { "hash" => "c" * 40, "at" => "2026-12-01T09:30:00Z", "subject" => "Fix the list" },
      { "hash" => "e" * 40, "at" => "2026-12-01T10:00:00Z", "subject" => "Fix the page" }
    ] }, after)
    assert_equal [], PullRequestState.after_review("f" * 40, commits.first(5) + [ commit("f" * 40) ])["commits"]
  end

  test "a reviewed head that the PR no longer has is a rebase or a force-push, with no commits and no fallback by date" do
    commits = [ commit("a" * 40), commit("c" * 40, at: Time.utc(2030, 1, 1)) ]

    assert_equal({ "status" => "head_not_in_pr", "reviewed_head" => "b" * 40, "commits" => [] },
      PullRequestState.after_review("b" * 40, commits))
    assert_equal "head_not_in_pr", PullRequestState.after_review("a" * 6, commits)["status"], "a hash of 6 characters matches nothing"
  end

  test "a record with no reviewed head gives no commits" do
    assert_equal({ "status" => "no_reviewed_head", "reviewed_head" => nil, "commits" => [] },
      PullRequestState.after_review(nil, [ commit("a" * 40) ]))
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
