# frozen_string_literal: true

require "net/http"
require "json"

# The boundary to the forges that host the PRs of the Review records:
# Bitbucket Cloud (Forge::Bitbucket) and GitHub (Forge::Github). An adapter
# reads a PR into a Forge::PullRequest, so that the job and the pages never
# see a forge's JSON. A failure is a ReadFailed whose text names the call
# and the status: never a token, never an answer body.
module Forge
  # What a forge says of a PR now. title is its title; state is "open", "merged" or "closed";
  # merge_commit is the full hash, of a merged PR only; closed_at is the
  # time of the merge or of the close, nil for an open PR.
  PullRequest = Data.define(:title, :state, :base, :merge_commit, :closed_at)

  # One commit of a PR. sha is the full hash, at the commit's time (UTC),
  # subject the first line of its message, and parents the full hashes of
  # its parents.
  Commit = Data.define(:sha, :at, :subject, :parents)

  # A PR that an adapter knows. url is its row's url
  # (PullRequestState.url_key); repo is owner/name on the forge.
  Link = Data.define(:url, :adapter, :repo, :number)

  # A read that failed. stop? is true when the forge limits the rate, fails
  # or does not answer: the rest of its PRs wait for the next run.
  class ReadFailed < StandardError
    def initialize(message, stop: false)
      @stop = stop
      super(message)
    end

    def stop?
      @stop
    end
  end

  # One part of a repository's path: no "." or ".." alone, so that the
  # API URL that an adapter makes from it stays on the repository.
  SEGMENT = %r{(?!\.\.?/)[a-z0-9_.-]+}

  OPEN_TIMEOUT_SECONDS = 5
  READ_TIMEOUT_SECONDS = 10

  HINTS = {
    401 => "the token is not valid: save a token on Settings → Agent sessions",
    403 => "the token cannot read the repository: save a token on Settings → Agent sessions",
    404 => "the PR is not there, or the token cannot read its repository",
  }.freeze
  RATE_LIMIT_HINT = "the forge limits the rate: Console reads again in 10 minutes"

  # The adapter of each forge, by the host of its PRs.
  def self.adapters
    { "bitbucket.org" => Bitbucket, "github.com" => Github }
  end

  # The Link of a PR as a Review record has it, nil for a PR that no
  # adapter knows: local:<path>, another host, or another form of URL.
  def self.link(pr)
    url = PullRequestState.url_key(pr)
    uri = URI.parse(url)
    return nil unless uri.scheme == "https" && uri.userinfo.nil? && uri.port == 443 && uri.query.nil? && uri.fragment.nil?

    adapter = adapters[uri.host]
    match = adapter && adapter::PATH.match(uri.path)
    match && Link.new(url: url, adapter: adapter, repo: match[:repo], number: match[:number].to_i)
  rescue URI::InvalidURIError
    nil
  end

  # The JSON that forge (its name) answers to a GET of url with headers.
  # call names the read in an error. basic_auth is [user, password] or nil.
  def self.get_json(forge, call, url, headers: {}, basic_auth: nil)
    uri = URI(url)
    response = Net::HTTP.start(uri.host, uri.port, use_ssl: true, open_timeout: OPEN_TIMEOUT_SECONDS,
      read_timeout: READ_TIMEOUT_SECONDS) do |http|
      request = Net::HTTP::Get.new(uri)
      request["Accept"] = "application/json"
      request["User-Agent"] = "solidtrace"
      headers.each { |name, value| request[name] = value }
      request.basic_auth(*basic_auth) if basic_auth
      http.request(request)
    end
    status = response.code.to_i
    unless status.between?(200, 299)
      # GitHub answers 403, not 429, when the hourly limit of a token, or
      # of a read with no token, is used up.
      limited = status == 429 || (status == 403 && response["x-ratelimit-remaining"] == "0")
      hint = limited ? RATE_LIMIT_HINT : HINTS[status]
      raise ReadFailed.new("#{call}: #{forge} answered #{status}#{" (#{hint})" if hint}", stop: limited || status >= 500)
    end
    JSON.parse(response.body)
  rescue JSON::ParserError
    raise ReadFailed, "#{call}: #{forge} gave an answer that is not JSON"
  rescue Net::OpenTimeout, Net::ReadTimeout, SocketError, SystemCallError, IOError, OpenSSL::SSL::SSLError => e
    raise ReadFailed.new("#{call}: Console cannot reach #{forge} (#{e.class})", stop: true)
  end

  # The items of a list in a forge's answer, each a JSON object.
  def self.items(forge, call, list)
    return list if list.is_a?(Array) && list.all?(Hash)

    raise ReadFailed, "#{call}: #{forge} gave an answer that is not the expected JSON"
  end

  # A Commit from the fields of a commit in a forge's answer. Its subject
  # is the first line of message.
  def self.commit(forge, call, sha:, date:, message:, parents:)
    raise ReadFailed, "#{call}: #{forge} gave a commit with no hash" unless sha.is_a?(String) && sha.present?

    Commit.new(sha: sha, at: time(forge, call, date), subject: message.to_s.lines.first.to_s.strip, parents: parents)
  end

  # The time of an ISO 8601 text in a forge's answer.
  def self.time(forge, call, text)
    Time.iso8601(text.to_s).utc
  rescue ArgumentError
    raise ReadFailed, "#{call}: #{forge} gave the time #{text.inspect}, which Console cannot read"
  end
end
