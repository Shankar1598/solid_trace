# frozen_string_literal: true

module Forge
  # Reads a PR on GitHub with the REST API.
  # With no token, it reads a public repository.
  class Github
    NAME = "GitHub"
    API = "https://api.github.com"
    PATH = %r{\A/(?<repo>#{SEGMENT}/#{SEGMENT})/pull/(?<number>\d+)\z}
    # The most commits of one page of a PR's commits.
    PER_PAGE = 100

    def self.for(project)
      new(token: project.readable_forge_token(:github_token))
    end

    def initialize(token: nil)
      @token = token
    end

    def read(link)
      call = "read PR #{link.number}"
      pr = Forge.get_json(NAME, call, "#{API}/repos/#{link.repo}/pulls/#{link.number}", headers: headers)
      title = pr["title"].to_s
      base = pr.dig("base", "ref")
      if pr["merged_at"]
        PullRequest.new(title: title, state: "merged", base: base, merge_commit: pr["merge_commit_sha"],
          closed_at: Forge.time(NAME, call, pr["merged_at"]))
      elsif pr["state"] == "closed"
        PullRequest.new(title: title, state: "closed", base: base, merge_commit: nil, closed_at: Forge.time(NAME, call, pr["closed_at"]))
      elsif pr["state"] == "open"
        PullRequest.new(title: title, state: "open", base: base, merge_commit: nil, closed_at: nil)
      else
        raise ReadFailed, "#{call}: #{NAME} gave the state #{pr["state"].inspect}, which Console does not know"
      end
    end

    # The PR's commits, oldest first, as GitHub gives them: at most 250, in
    # pages of PER_PAGE. A page with fewer is the last one.
    def commits(link)
      call = "read the commits of PR #{link.number}"
      commits = []
      (1..).each do |page|
        items = Forge.items(NAME, call, Forge.get_json(NAME, call,
          "#{API}/repos/#{link.repo}/pulls/#{link.number}/commits?per_page=#{PER_PAGE}&page=#{page}", headers: headers))
        items.each do |item|
          parents = Forge.items(NAME, call, item["parents"] || []).map { |parent| parent["sha"] }
          commits << Forge.commit(NAME, call, sha: item["sha"], date: item.dig("commit", "committer", "date"),
            message: item.dig("commit", "message"), parents: parents)
        end
        break if items.size < PER_PAGE
      end
      commits
    end

    private

    def headers
      headers = { "Accept" => "application/vnd.github+json", "X-GitHub-Api-Version" => "2022-11-28" }
      headers["Authorization"] = "Bearer #{@token}" if @token
      headers
    end
  end
end
