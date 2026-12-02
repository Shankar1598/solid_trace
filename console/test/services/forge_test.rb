# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

# The forge adapters: which PR URLs they know, and what they read from
# Bitbucket Cloud's and GitHub's answers, stubbed in the shape of their
# APIs (cli/forge/forge_test.go has the same shapes).
class ForgeTest < ActiveSupport::TestCase
  BITBUCKET_PR = "https://api.bitbucket.org/2.0/repositories/acme/shop/pullrequests/7"
  GITHUB_PR = "https://api.github.com/repos/acme/shop/pulls/7"
  MERGE = "0123456789abcdef0123456789abcdef01234567"

  def bitbucket_link
    Forge.link("https://bitbucket.org/acme/shop/pull-requests/7")
  end

  def github_link
    Forge.link("https://github.com/acme/shop/pull/7")
  end

  def stub_json(url, body, status: 200)
    stub_request(:get, url).to_return(status: status, body: body.to_json, headers: { "Content-Type" => "application/json" })
  end

  # Which URLs

  test "a PR URL on bitbucket.org or github.com gives its adapter, its repository and its number" do
    link = Forge.link("https://Bitbucket.org/Acme/Shop/pull-requests/7/")

    assert_equal [ "https://bitbucket.org/acme/shop/pull-requests/7", Forge::Bitbucket, "acme/shop", 7 ],
      [ link.url, link.adapter, link.repo, link.number ]
    assert_equal [ Forge::Github, "acme/.github", 12 ],
      Forge.link("https://github.com/acme/.github/pull/12").then { |l| [ l.adapter, l.repo, l.number ] }
  end

  test "a PR in local mode, on another host or in another form of URL is not read" do
    [
      "", "local:.scratch/pr.md", "https://gitlab.com/acme/shop/-/merge_requests/7", "http://github.com/acme/shop/pull/7",
      "https://github.com/acme/shop/pull/7/files", "https://github.com/acme/shop/pull/7?x=1", "https://github.com/acme/../pull/7",
      "https://bitbucket.org/acme/shop/pull/7", "https://token@github.com/acme/shop/pull/7", "https://github.com:8443/acme/shop/pull/7",
      "not a url at all"
    ].each { |pr| assert_nil Forge.link(pr), pr }
  end

  # Bitbucket

  test "Bitbucket: an open PR gives its target branch, with the access token as Bearer" do
    asked = stub_json(BITBUCKET_PR, { state: "OPEN", destination: { branch: { name: "main" } } })
      .with(headers: { "Authorization" => "Bearer bb-token" })

    pr = Forge::Bitbucket.new(token: "bb-token").read(bitbucket_link)

    assert_requested asked
    assert_equal Forge::PullRequest.new(state: "open", base: "main", merge_commit: nil, closed_at: nil), pr
  end

  test "Bitbucket: a merged PR gives the full hash and the time of its merge commit, with an email as Basic auth" do
    stub_json(BITBUCKET_PR, { state: "MERGED", destination: { branch: { name: "main" } }, merge_commit: { hash: MERGE[0, 12] },
                              updated_on: "2026-11-30T12:00:00.000000+00:00" })
      .with(basic_auth: [ "ada@acme.test", "bb-token" ])
    stub_json("https://api.bitbucket.org/2.0/repositories/acme/shop/commit/#{MERGE[0, 12]}", { hash: MERGE, date: "2026-11-30T10:00:00+00:00" })
      .with(basic_auth: [ "ada@acme.test", "bb-token" ])

    pr = Forge::Bitbucket.new(token: "bb-token", email: "ada@acme.test").read(bitbucket_link)

    assert_equal Forge::PullRequest.new(state: "merged", base: "main", merge_commit: MERGE, closed_at: Time.utc(2026, 11, 30, 10)), pr
  end

  test "Bitbucket: a declined or a superseded PR is closed, at its last update" do
    %w[DECLINED SUPERSEDED].each do |state|
      stub_json(BITBUCKET_PR, { state: state, destination: { branch: { name: "main" } }, updated_on: "2026-11-29T08:30:00.5+00:00" })

      pr = Forge::Bitbucket.new(token: "bb-token").read(bitbucket_link)

      assert_equal [ "closed", nil, Time.utc(2026, 11, 29, 8, 30, 0.5) ], [ pr.state, pr.merge_commit, pr.closed_at ], state
    end
  end

  test "Bitbucket: a state that Console does not know is a failure that does not stop the forge" do
    stub_json(BITBUCKET_PR, { state: "DRAFT" })

    failed = assert_raises(Forge::ReadFailed) { Forge::Bitbucket.new(token: "bb-token").read(bitbucket_link) }

    assert_equal 'read PR 7: Bitbucket gave the state "DRAFT", which Console does not know', failed.message
    assert_not failed.stop?
  end

  test "Bitbucket: the adapter of an Agent Project with no token is none, so its PRs are not read" do
    project = create(:project, agent: true)
    assert_nil Forge::Bitbucket.for(project)

    project.update!(bitbucket_token: "bb-token")
    assert_kind_of Forge::Bitbucket, Forge::Bitbucket.for(project)
  end

  # GitHub

  test "GitHub: an open, a merged and a closed PR, with no token for a public repository" do
    asked = stub_json(GITHUB_PR, { state: "open", base: { ref: "main" }, merged_at: nil, closed_at: nil })
      .with { |request| !request.headers.key?("Authorization") }
    assert_equal Forge::PullRequest.new(state: "open", base: "main", merge_commit: nil, closed_at: nil),
      Forge::Github.for(create(:project, agent: true)).read(github_link)
    assert_requested asked

    stub_json(GITHUB_PR, { state: "closed", base: { ref: "main" }, merged_at: "2026-11-30T10:00:00Z", merge_commit_sha: MERGE,
                           closed_at: "2026-11-30T10:00:00Z" })
    assert_equal Forge::PullRequest.new(state: "merged", base: "main", merge_commit: MERGE, closed_at: Time.utc(2026, 11, 30, 10)),
      Forge::Github.new.read(github_link)

    stub_json(GITHUB_PR, { state: "closed", base: { ref: "release" }, merged_at: nil, merge_commit_sha: MERGE, closed_at: "2026-11-29T09:00:00Z" })
    assert_equal Forge::PullRequest.new(state: "closed", base: "release", merge_commit: nil, closed_at: Time.utc(2026, 11, 29, 9)),
      Forge::Github.new.read(github_link)
  end

  test "GitHub: a token goes as Bearer" do
    asked = stub_json(GITHUB_PR, { state: "open", base: { ref: "main" } }).with(headers: { "Authorization" => "Bearer gh-token" })

    Forge::Github.new(token: "gh-token").read(github_link)

    assert_requested asked
  end

  # Failures

  test "a refusal names the call and the status, never the token, and does not stop the forge" do
    { 401 => "the token is not valid", 403 => "the token cannot read the repository", 404 => "the PR is not there" }.each do |status, hint|
      stub_json(BITBUCKET_PR, { error: { message: "bb-token is bad" } }, status: status)

      failed = assert_raises(Forge::ReadFailed) { Forge::Bitbucket.new(token: "bb-token", email: "ada@acme.test").read(bitbucket_link) }

      assert_match "read PR 7: Bitbucket answered #{status} (#{hint}", failed.message
      assert_no_match "bb-token", failed.message
      assert_not failed.stop?, status
    end
  end

  test "a rate limit, a server failure or no answer stops the forge for this run" do
    [ 500, 503 ].each do |status|
      stub_json(GITHUB_PR, {}, status: status)
      failed = assert_raises(Forge::ReadFailed) { Forge::Github.new(token: "gh-token").read(github_link) }
      assert failed.stop?, status
      assert_equal "read PR 7: GitHub answered #{status}", failed.message
    end

    [ [ 429, {} ], [ 403, { "X-RateLimit-Remaining" => "0" } ] ].each do |status, headers|
      stub_request(:get, GITHUB_PR).to_return(status: status, body: "{}", headers: headers)
      failed = assert_raises(Forge::ReadFailed) { Forge::Github.new.read(github_link) }
      assert failed.stop?, status
      assert_equal "read PR 7: GitHub answered #{status} (the forge limits the rate: Console reads again in 10 minutes)", failed.message
    end

    stub_request(:get, GITHUB_PR).to_timeout
    failed = assert_raises(Forge::ReadFailed) { Forge::Github.new(token: "gh-token").read(github_link) }
    assert failed.stop?
    assert_match "Console cannot reach GitHub", failed.message
  end

  test "an answer that is not JSON is a failure of that PR only" do
    stub_request(:get, GITHUB_PR).to_return(status: 200, body: "<html>")

    failed = assert_raises(Forge::ReadFailed) { Forge::Github.new.read(github_link) }

    assert_equal "read PR 7: GitHub gave an answer that is not JSON", failed.message
    assert_not failed.stop?
  end
end
