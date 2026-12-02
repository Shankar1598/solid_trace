# frozen_string_literal: true

module Forge
  # Reads a PR on Bitbucket Cloud with the 2.0 API. With an email, the token
  # is an Atlassian API token for Basic auth; else it is an access token for
  # Bearer auth.
  class Bitbucket
    NAME = "Bitbucket"
    API = "https://api.bitbucket.org/2.0"
    PATH = %r{\A/(?<repo>#{SEGMENT}/#{SEGMENT})/pull-requests/(?<number>\d+)\z}
    STATES = { "OPEN" => "open", "MERGED" => "merged", "DECLINED" => "closed", "SUPERSEDED" => "closed" }.freeze

    # The adapter of the Agent Project, or nil when it has no Bitbucket
    # token: then its Bitbucket PRs are not read.
    def self.for(project)
      token = project.readable_forge_token(:bitbucket_token)
      token && new(token: token, email: project.bitbucket_email)
    end

    def initialize(token:, email: nil)
      @token = token
      @email = email
    end

    def read(link)
      repo = "#{API}/repositories/#{link.repo}"
      call = "read PR #{link.number}"
      pr = get(call, "#{repo}/pullrequests/#{link.number}")
      state = STATES[pr["state"]]
      raise ReadFailed, "#{call}: #{NAME} gave the state #{pr["state"].inspect}, which Console does not know" unless state

      title = pr["title"].to_s
      base = pr.dig("destination", "branch", "name")
      hash = pr.dig("merge_commit", "hash")
      if state == "merged" && hash
        # The PR gives 12 characters of the merge commit's hash, and no time.
        commit_call = "read the commit #{hash}"
        commit = get(commit_call, "#{repo}/commit/#{ERB::Util.url_encode(hash)}")
        return PullRequest.new(title: title, state: state, base: base, merge_commit: commit["hash"],
          closed_at: Forge.time(NAME, commit_call, commit["date"]))
      end

      closed_at = Forge.time(NAME, call, pr["updated_on"]) unless state == "open"
      PullRequest.new(title: title, state: state, base: base, merge_commit: nil, closed_at: closed_at)
    end

    # The PR's commits, oldest first. Bitbucket gives them newest first, in
    # pages that each give the URL of the next. The list of a merged PR also
    # has the PR's merge commit.
    def commits(link)
      call = "read the commits of PR #{link.number}"
      url = "#{API}/repositories/#{link.repo}/pullrequests/#{link.number}/commits?pagelen=100"
      commits = []
      while url
        # The token goes only to the API.
        raise ReadFailed, "#{call}: #{NAME} gave a page that is not on #{API}" unless url.is_a?(String) && url.start_with?("#{API}/")

        page = get(call, url)
        Forge.items(NAME, call, page["values"]).each do |item|
          parents = Forge.items(NAME, call, item["parents"] || []).map { |parent| parent["hash"] }
          commits << Forge.commit(NAME, call, sha: item["hash"], date: item["date"], message: item["message"], parents: parents)
        end
        url = page["next"]
      end
      commits.reverse
    end

    private

    def get(call, url)
      if @email
        Forge.get_json(NAME, call, url, basic_auth: [ @email, @token ])
      else
        Forge.get_json(NAME, call, url, headers: { "Authorization" => "Bearer #{@token}" })
      end
    end
  end
end
