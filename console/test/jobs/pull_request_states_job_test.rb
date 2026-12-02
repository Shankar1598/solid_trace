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

  def stub_records(prs, project: @project)
    rows = prs.map { |pr| { key: pr, pr: pr, round: 1 } }
    stub_request(:post, "#{EventStore.base_url}/api/#{project.id}/review-records")
      .to_return(status: 200, body: { review_records: rows, more: false }.to_json, headers: { "Content-Type" => "application/json" })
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

  test "one run at a time: a run that overlaps one still going is dropped" do
    assert_equal 1, PullRequestStatesJob.concurrency_limit
    assert_equal :discard, PullRequestStatesJob.concurrency_on_conflict
  end
end
