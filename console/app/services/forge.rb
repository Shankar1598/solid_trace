# frozen_string_literal: true

require "net/http"
require "json"

module Forge
  PullRequest = Data.define(:title, :state, :base, :merge_commit, :closed_at)

  Commit = Data.define(:sha, :at, :subject, :parents)

  Link = Data.define(:url, :adapter, :repo, :number)

  class ReadFailed < StandardError
    def initialize(message, stop: false)
      @stop = stop
      super(message)
    end

    def stop?
      @stop
    end
  end

  SEGMENT = %r{(?!\.\.?/)[a-z0-9_.-]+}

  OPEN_TIMEOUT_SECONDS = 5
  READ_TIMEOUT_SECONDS = 10

  HINTS = {
    401 => "the token is not valid: set it with `solidtrace settings set agent_sessions.<forge>_token` (github or bitbucket), or ask your Claude",
    403 => "the token cannot read the repository: set a token that can with `solidtrace settings set agent_sessions.<forge>_token` (github or bitbucket), or ask your Claude",
    404 => "the PR is not there, or the token cannot read its repository",
  }.freeze
  RATE_LIMIT_HINT = "the forge limits the rate: Console reads again in 10 minutes"

  def self.adapters
    { "bitbucket.org" => Bitbucket, "github.com" => Github }
  end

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

  def self.items(forge, call, list)
    return list if list.is_a?(Array) && list.all?(Hash)

    raise ReadFailed, "#{call}: #{forge} gave an answer that is not the expected JSON"
  end

  def self.commit(forge, call, sha:, date:, message:, parents:)
    raise ReadFailed, "#{call}: #{forge} gave a commit with no hash" unless sha.is_a?(String) && sha.present?

    Commit.new(sha: sha, at: time(forge, call, date), subject: message.to_s.lines.first.to_s.strip, parents: parents)
  end

  def self.time(forge, call, text)
    Time.iso8601(text.to_s).utc
  rescue ArgumentError
    raise ReadFailed, "#{call}: #{forge} gave the time #{text.inspect}, which Console cannot read"
  end
end
