# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

# PullRequestStatesJob: the state of each PR of each Agent Project's Review
# records, from its forge. EventStore's list and the forges' answers are
# stubbed in the shapes of their APIs.
class PullRequestStatesJobTest < ActiveSupport::TestCase
  BITBUCKET = "https://bitbucket.org/acme/shop/pull-requests"
  GITHUB = "https://github.com/acme/shop/pull"
  BITBUCKET_API = "https://api.bitbucket.org/2.0/repositories/acme/shop"
  GITHUB_API = "https://api.github.com/repos/acme/shop"
  MERGE = "0123456789abcdef0123456789abcdef01234567"

  setup do
    @project = create(:project, agent: true, bitbucket_token: "bb-token")
    create(:project) # not an Agent Project: never read
  end

  # The list of the Review records of prs, and the newest record of each:
  # with one reviewed run whose head is heads[pr], or with no head.
  def stub_records(prs, project: @project, heads: {})
    rows = prs.map { |pr| { key: pr, pr: pr, round: 1 } }
    stub_request(:post, "#{EventStore.base_url}/api/#{project.id}/review-records")
      .to_return(status: 200, body: { review_records: rows, more: false }.to_json, headers: { "Content-Type" => "application/json" })
    stub_request(:post, "#{EventStore.base_url}/api/#{project.id}/review-records/record").to_return do |request|
      pr = JSON.parse(request.body)["key"]
      record = { pr: pr, round: 1, reviews: [ { run: 1, start: "2026-12-01T08:00:00Z", head: heads[pr] } ] }
      { status: 200, body: { review_record: { key: pr, pr: pr }, record: record.to_json, rounds: [] }.to_json,
        headers: { "Content-Type" => "application/json" } }
    end
  end

  # A commit as Bitbucket (hash:) or GitHub (sha:) lists it.
  def bitbucket_commit(hash, date, message, parents: [ "0" * 40 ])
    { hash: hash, date: date, message: message, parents: parents.map { |parent| { hash: parent } } }
  end

  def github_commit(sha, date, message, parents: [ "0" * 40 ])
    { sha: sha, commit: { message: message, committer: { date: date } }, parents: parents.map { |parent| { sha: parent } } }
  end

  def stub_forge(url, body, status: 200)
    stub_request(:get, url).to_return(status: status, body: body.to_json, headers: { "Content-Type" => "application/json" })
  end

  def row(pr)
    @project.pull_request_states.find_by(url: PullRequestState.url_key(pr))
  end

  test "a run keeps the state of each PR that a forge adapter knows, each PR once" do
    stub_records([ "#{BITBUCKET}/1", "#{BITBUCKET}/1/", "#{GITHUB}/2", "local:.scratch/pr.md", "" ])
    stub_forge("#{BITBUCKET_API}/pullrequests/1", { state: "MERGED", destination: { branch: { name: "main" } }, merge_commit: { hash: MERGE[0, 12] } })
    commit = stub_forge("#{BITBUCKET_API}/commit/#{MERGE[0, 12]}", { hash: MERGE, date: "2026-11-30T10:00:00+00:00" })
    stub_forge("#{GITHUB_API}/pulls/2", { state: "open", base: { ref: "main" } })

    travel_to Time.utc(2026, 12, 2, 9) do
      PullRequestStatesJob.perform_now
    end

    assert_requested commit, times: 1
    assert_equal 2, @project.pull_request_states.count
    assert_equal [ "merged", "main", MERGE, Time.utc(2026, 11, 30, 10), Time.utc(2026, 12, 2, 9), nil ],
      row("#{BITBUCKET}/1").attributes.values_at("state", "base", "merge_commit", "closed_at", "checked_at", "error")
    assert_equal [ "open", nil ], row("#{GITHUB}/2").attributes.values_at("state", "closed_at")
  end

  test "a second run writes the same rows, and does not read a merged or closed PR again" do
    stub_records([ "#{GITHUB}/1", "#{GITHUB}/2", "#{GITHUB}/3" ])
    merged = stub_forge("#{GITHUB_API}/pulls/1", { state: "closed", base: { ref: "main" }, merged_at: "2026-11-30T10:00:00Z", merge_commit_sha: MERGE })
    closed = stub_forge("#{GITHUB_API}/pulls/2", { state: "closed", base: { ref: "main" }, closed_at: "2026-11-29T10:00:00Z" })
    open = stub_forge("#{GITHUB_API}/pulls/3", { state: "open", base: { ref: "main" } })

    PullRequestStatesJob.perform_now
    first = @project.pull_request_states.order(:url).map { |r| r.attributes.except("checked_at", "updated_at") }
    PullRequestStatesJob.perform_now

    assert_equal first, @project.pull_request_states.order(:url).map { |r| r.attributes.except("checked_at", "updated_at") }
    assert_requested merged, times: 1
    assert_requested closed, times: 1
    assert_requested open, times: 2
  end

  test "a merged PR whose row has no title is read one more time, and the run keeps its title" do
    stub_records([ "#{GITHUB}/1" ])
    @project.pull_request_states.create!(url: "#{GITHUB}/1", state: "merged", base: "main", merge_commit: MERGE, checked_at: 1.day.ago)
    merged = stub_forge("#{GITHUB_API}/pulls/1", { title: "Fix the cart", state: "closed", base: { ref: "main" }, merged_at: "2026-11-30T10:00:00Z", merge_commit_sha: MERGE })

    2.times { PullRequestStatesJob.perform_now }

    assert_requested merged, times: 1
    assert_equal [ "Fix the cart", "merged" ], row("#{GITHUB}/1").attributes.values_at("title", "state")
  end

  test "a refusal sets the error of that PR's row, keeps its last state, and the other PRs are still read" do
    stub_records([ "#{GITHUB}/1", "#{GITHUB}/2", "#{GITHUB}/3" ])
    @project.pull_request_states.create!(url: "#{GITHUB}/1", state: "open", base: "main", checked_at: 1.hour.ago)
    stub_forge("#{GITHUB_API}/pulls/1", { message: "Not Found" }, status: 404)
    stub_forge("#{GITHUB_API}/pulls/2", { message: "Bad credentials" }, status: 401)
    stub_forge("#{GITHUB_API}/pulls/3", { state: "open", base: { ref: "main" } })

    PullRequestStatesJob.perform_now

    assert_equal [ "open", "read PR 1: GitHub answered 404 (the PR is not there, or the token cannot read its repository)" ],
      row("#{GITHUB}/1").attributes.values_at("state", "error")
    assert_equal [ nil, true ], row("#{GITHUB}/2").then { |r| [ r.state, r.error.start_with?("read PR 2: GitHub answered 401") ] }
    assert_equal [ "open", nil ], row("#{GITHUB}/3").attributes.values_at("state", "error")
  end

  test "a good read clears the error of the PR's row" do
    stub_records([ "#{GITHUB}/1" ])
    @project.pull_request_states.create!(url: "#{GITHUB}/1", error: "read PR 1: GitHub answered 404")
    stub_forge("#{GITHUB_API}/pulls/1", { state: "open", base: { ref: "main" } })

    PullRequestStatesJob.perform_now

    assert_equal [ "open", nil ], row("#{GITHUB}/1").attributes.values_at("state", "error")
  end

  test "a rate limit or a forge failure stops that forge for the run, and the other forge is still read" do
    stub_records([ "#{GITHUB}/1", "#{GITHUB}/2", "#{BITBUCKET}/3" ])
    stub_forge("#{GITHUB_API}/pulls/1", { message: "rate limit" }, status: 429)
    second = stub_forge("#{GITHUB_API}/pulls/2", { state: "open", base: { ref: "main" } })
    stub_forge("#{BITBUCKET_API}/pullrequests/3", { state: "OPEN", destination: { branch: { name: "main" } } })

    PullRequestStatesJob.perform_now

    assert_not_requested second
    assert_equal "read PR 1: GitHub answered 429 (the forge limits the rate: Console reads again in 10 minutes)", row("#{GITHUB}/1").error
    assert_nil row("#{GITHUB}/2")
    assert_equal "open", row("#{BITBUCKET}/3").state
  end

  test "with no Bitbucket token, the Bitbucket PRs are not read" do
    @project.update!(bitbucket_token: nil)
    stub_records([ "#{BITBUCKET}/1" ])

    PullRequestStatesJob.perform_now

    assert_not_requested :get, %r{api\.bitbucket\.org}
    assert_equal 0, @project.pull_request_states.count
  end

  test "when EventStore cannot list the Review records, the run reads nothing and the next Agent Project is still read" do
    other = create(:project, agent: true, organization: create(:organization))
    stub_request(:post, "#{EventStore.base_url}/api/#{@project.id}/review-records").to_return(status: 500, body: "boom")
    stub_records([ "#{GITHUB}/1" ], project: other)
    stub_forge("#{GITHUB_API}/pulls/1", { state: "open", base: { ref: "main" } })

    PullRequestStatesJob.perform_now

    assert_equal 0, @project.pull_request_states.count
    assert_equal "open", other.pull_request_states.sole.state
  end

  # After the review

  test "an open GitHub PR keeps its commits after the reviewed head, oldest first, from all the pages, with no merge commit" do
    reviewed = "b" * 40
    stub_records([ "#{GITHUB}/1" ], heads: { "#{GITHUB}/1" => reviewed })
    stub_forge("#{GITHUB_API}/pulls/1", { state: "open", base: { ref: "main" } })
    first_page = [ github_commit("a" * 40, "2026-11-30T08:00:00Z", "Before the review"),
                   github_commit(reviewed, "2026-12-01T07:00:00Z", "Reviewed") ] +
      (1..97).map { |n| github_commit(n.to_s.rjust(40, "1"), "2026-12-01T09:00:00Z", "Change #{n}") } +
      [ github_commit("d" * 40, "2026-12-01T10:00:00Z", "Merge main into the branch", parents: [ "c" * 40, "9" * 40 ]) ]
    stub_forge("#{GITHUB_API}/pulls/1/commits?per_page=100&page=1", first_page)
    stub_forge("#{GITHUB_API}/pulls/1/commits?per_page=100&page=2", [ github_commit("e" * 40, "2026-12-01T11:00:00+02:00", "Fix the page\n\nThe body.") ])

    PullRequestStatesJob.perform_now

    after_review = row("#{GITHUB}/1").after_review
    assert_equal [ "known", reviewed, 98 ], [ after_review["status"], after_review["reviewed_head"], after_review["commits"].size ]
    assert_equal({ "hash" => "1" * 39 + "1", "at" => "2026-12-01T09:00:00Z", "subject" => "Change 1" }, after_review["commits"].first)
    assert_equal({ "hash" => "e" * 40, "at" => "2026-12-01T09:00:00Z", "subject" => "Fix the page" }, after_review["commits"].last)
    assert_not_includes after_review["commits"].pluck("hash"), "d" * 40
  end

  test "the run that first sees a Bitbucket PR merged writes its last after_review, and the next run reads it no more" do
    stub_records([ "#{BITBUCKET}/1" ], heads: { "#{BITBUCKET}/1" => "b" * 40 })
    stub_forge("#{BITBUCKET_API}/pullrequests/1", { state: "MERGED", destination: { branch: { name: "main" } }, merge_commit: { hash: MERGE[0, 12] } })
    stub_forge("#{BITBUCKET_API}/commit/#{MERGE[0, 12]}", { hash: MERGE, date: "2026-12-01T12:00:00+00:00" })
    # Bitbucket gives the newest first, the PR's merge commit first of all.
    commits = stub_forge("#{BITBUCKET_API}/pullrequests/1/commits?pagelen=100", {
      values: [ bitbucket_commit(MERGE, "2026-12-01T12:00:00+00:00", "Merged in feature (pull request #1)", parents: [ "9" * 40, "c" * 40 ]),
                bitbucket_commit("c" * 40, "2026-12-01T10:00:00+00:00", "Fix the list") ],
      next: "#{BITBUCKET_API}/pullrequests/1/commits?pagelen=100&page=2",
    })
    stub_forge("#{BITBUCKET_API}/pullrequests/1/commits?pagelen=100&page=2",
      { values: [ bitbucket_commit("b" * 40, "2026-12-01T07:00:00+00:00", "Reviewed"), bitbucket_commit("a" * 40, "2026-11-30T07:00:00+00:00", "First") ] })

    2.times { PullRequestStatesJob.perform_now }

    assert_requested commits, times: 1
    assert_equal [ "merged", nil ], row("#{BITBUCKET}/1").attributes.values_at("state", "error")
    assert_equal({ "status" => "known", "reviewed_head" => "b" * 40,
                   "commits" => [ { "hash" => "c" * 40, "at" => "2026-12-01T10:00:00Z", "subject" => "Fix the list" } ] },
      row("#{BITBUCKET}/1").after_review)
  end

  test "a PR without the reviewed head is a rebase, and a record with no head does not read the commits" do
    stub_records([ "#{GITHUB}/1", "#{GITHUB}/2" ], heads: { "#{GITHUB}/1" => "b" * 40 })
    stub_forge("#{GITHUB_API}/pulls/1", { state: "open", base: { ref: "main" } })
    stub_forge("#{GITHUB_API}/pulls/1/commits?per_page=100&page=1", [ github_commit("f" * 40, "2026-12-01T09:00:00Z", "Rebased") ])
    stub_forge("#{GITHUB_API}/pulls/2", { state: "open", base: { ref: "main" } })

    PullRequestStatesJob.perform_now

    assert_equal({ "status" => "head_not_in_pr", "reviewed_head" => "b" * 40, "commits" => [] }, row("#{GITHUB}/1").after_review)
    assert_equal({ "status" => "no_reviewed_head", "reviewed_head" => nil, "commits" => [] }, row("#{GITHUB}/2").after_review)
    assert_not_requested :get, "#{GITHUB_API}/pulls/2/commits?per_page=100&page=1"
  end

  test "a failed read of the commits keeps the state just read and the last after_review, and the PR is read again" do
    stub_records([ "#{GITHUB}/1", "#{GITHUB}/2" ], heads: { "#{GITHUB}/1" => "b" * 40, "#{GITHUB}/2" => "b" * 40 })
    last = { "status" => "known", "reviewed_head" => "b" * 40, "commits" => [] }
    @project.pull_request_states.create!(url: "#{GITHUB}/1", state: "open", after_review: last)
    merged = stub_forge("#{GITHUB_API}/pulls/1", { state: "closed", base: { ref: "main" }, merged_at: "2026-12-01T12:00:00Z", merge_commit_sha: MERGE })
    stub_forge("#{GITHUB_API}/pulls/1/commits?per_page=100&page=1", { message: "Not Found" }, status: 404)
    stub_forge("#{GITHUB_API}/pulls/2", { state: "open", base: { ref: "main" } })
    second = stub_forge("#{GITHUB_API}/pulls/2/commits?per_page=100&page=1", [])

    travel_to Time.utc(2026, 12, 2, 9) do
      PullRequestStatesJob.perform_now
    end

    assert_equal [ "merged", MERGE, Time.utc(2026, 12, 2, 9), "read the commits of PR 1: GitHub answered 404 (the PR is not there, or the token cannot read its repository)", last ],
      row("#{GITHUB}/1").attributes.values_at("state", "merge_commit", "checked_at", "error", "after_review")
    assert_requested second
    assert_equal "head_not_in_pr", row("#{GITHUB}/2").after_review["status"]

    PullRequestStatesJob.perform_now
    assert_requested merged, times: 2
  end

  test "a rate limit on the commits stops that forge for the run" do
    stub_records([ "#{GITHUB}/1", "#{GITHUB}/2" ], heads: { "#{GITHUB}/1" => "b" * 40 })
    stub_forge("#{GITHUB_API}/pulls/1", { state: "open", base: { ref: "main" } })
    stub_request(:get, "#{GITHUB_API}/pulls/1/commits?per_page=100&page=1").to_return(status: 429, body: "{}")
    second = stub_forge("#{GITHUB_API}/pulls/2", { state: "open", base: { ref: "main" } })

    PullRequestStatesJob.perform_now

    assert_equal [ "open", true ], row("#{GITHUB}/1").then { |r| [ r.state, r.error.include?("limits the rate") ] }
    assert_not_requested second
  end

  test "one run at a time: a run that overlaps one still going is dropped" do
    assert_equal 1, PullRequestStatesJob.concurrency_limit
    assert_equal :discard, PullRequestStatesJob.concurrency_on_conflict
  end
end
