# frozen_string_literal: true

module Forge
  # Reads a PR on GitHub with the REST API, as cli/forge/github.go does.
  # With no token, it reads a public repository.
  class Github
    NAME = "GitHub"
    API = "https://api.github.com"
    PATH = %r{\A/(?<repo>#{SEGMENT}/#{SEGMENT})/pull/(?<number>\d+)\z}

    def self.for(project)
      new(token: project.readable_forge_token(:github_token))
    end

    def initialize(token: nil)
      @token = token
    end

    def read(link)
      call = "read PR #{link.number}"
      pr = Forge.get_json(NAME, call, "#{API}/repos/#{link.repo}/pulls/#{link.number}", headers: headers)
      base = pr.dig("base", "ref")
      if pr["merged_at"]
        PullRequest.new(state: "merged", base: base, merge_commit: pr["merge_commit_sha"],
          closed_at: Forge.time(NAME, call, pr["merged_at"]))
      elsif pr["state"] == "closed"
        PullRequest.new(state: "closed", base: base, merge_commit: nil, closed_at: Forge.time(NAME, call, pr["closed_at"]))
      elsif pr["state"] == "open"
        PullRequest.new(state: "open", base: base, merge_commit: nil, closed_at: nil)
      else
        raise ReadFailed, "#{call}: #{NAME} gave the state #{pr["state"].inspect}, which Console does not know"
      end
    end

    private

    def headers
      headers = { "Accept" => "application/vnd.github+json", "X-GitHub-Api-Version" => "2022-11-28" }
      headers["Authorization"] = "Bearer #{@token}" if @token
      headers
    end
  end
end
