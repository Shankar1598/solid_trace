# frozen_string_literal: true

require "net/http"
require "json"

class Dispatcher
  class Unavailable < StandardError; end

  class Refused < StandardError
    attr_reader :status, :body

    def initialize(status, body)
      @status = status
      @body = body
      error = body.is_a?(Hash) ? body["error"].presence : nil
      super(error || "The Dispatcher refused the request (HTTP #{status}).")
    end

    def server_fault?
      status >= 500
    end
  end

  Result = Data.define(:answer, :error, :status) do
    def self.of
      new(answer: yield, error: nil, status: nil)
    rescue Refused => e
      new(answer: nil, error: FactorySettings.message(e), status: e.status)
    rescue Unavailable => e
      new(answer: nil, error: e.message, status: nil)
    end
  end

  OPEN_TIMEOUT = 3
  READ_TIMEOUT = 10
  SHORT = { open_timeout: 1, read_timeout: 3, max_retries: 0 }.freeze
  STATUS_PATH = "/api/v1/status"
  POLLED_PATH = %r{\A/api/v1/(?:runs|machines)(?:[/?]|\z)}
  # The first release whose Dispatcher gives the Run state that Console reads.
  NEEDED_VERSION = "v0.36.0"

  def self.on?(organization)
    organization&.dispatcher_url.present?
  end

  def self.no_url(organization)
    "The Organization #{organization.slug} has no Dispatcher URL. An Instance admin sets it in Settings → Instance."
  end

  def initialize(user:, organization:, limits: {})
    @user = user
    @organization = organization
    @url = organization.dispatcher_url
    @limits = { open_timeout: OPEN_TIMEOUT, read_timeout: READ_TIMEOUT }.merge(limits)
  end

  def request(method, path, body: nil)
    status, parsed = call(method, path, body)
    raise Refused.new(status, parsed) unless status.between?(200, 299)

    parsed
  end

  def run(id, detail: false)
    request(:get, "/api/v1/runs/#{ERB::Util.url_encode(id)}#{"?detail=1" if detail}")
  rescue Refused => e
    raise unless e.status == 404

    nil
  end

  # The largest limit that run_rows takes.
  MOST_RUN_ROWS = 500

  def run_rows(limit:, from: nil, to: nil, project: nil, state: nil, active: nil)
    query = { from: from&.utc&.iso8601(6), to: to&.utc&.iso8601(6), project: project, state: state,
              active: (1 if active), limit: limit }.compact
    request(:get, "/api/v1/runs?#{query.to_query}")
  end

  # A Dispatcher from before the Machines page has no such path.
  def machines
    request(:get, "/api/v1/machines")
  rescue Refused => e
    raise unless e.status == 404

    {}
  end

  def status
    code, parsed = call(:get, STATUS_PATH, nil, token: false)
    return parsed if [ 200, 503 ].include?(code) && parsed.is_a?(Hash) && parsed.key?("solidtrace")

    raise Refused.new(code, parsed)
  end

  private

  def call(method, path, body, token: true)
    raise Unavailable, self.class.no_url(@organization) if @url.blank?

    uri = URI.join("#{@url.chomp("/")}/", path.delete_prefix("/"))
    request = Net::HTTP.const_get(method.to_s.capitalize).new(uri)
    request["Authorization"] = "Bearer #{console_token(method, path)}" if token
    request["Accept"] = "application/json"
    if body
      request["Content-Type"] = "application/json"
      request.body = body.to_json
    end
    # Net::HTTP sends a GET, PUT or DELETE again after a timeout. A write
    # goes once: the second request would get the answer to a write that
    # the first one made.
    limits = method == :get ? @limits : { max_retries: 0 }.merge(@limits)
    response = Net::HTTP.start(uri.hostname, uri.port, use_ssl: uri.scheme == "https", **limits) do |http|
      http.request(request)
    end
    [ response.code.to_i, parse(response) ]
  rescue Timeout::Error # Net::OpenTimeout, Net::ReadTimeout and Net::WriteTimeout
    raise Unavailable, "The Dispatcher at #{@url} did not answer in time. Check that it runs and that Console " \
                       "can reach it at this URL."
  rescue Net::HTTPBadResponse, Net::HTTPHeaderSyntaxError, Net::ProtocolError, Zlib::Error
    raise Unavailable, "The Dispatcher at #{@url} did not answer with HTTP. Check that the Dispatcher URL is the " \
                       "Dispatcher's private API."
  rescue SocketError, SystemCallError, IOError, OpenSSL::SSL::SSLError, EOFError => e
    raise Unavailable, "Console could not connect to the Dispatcher at #{@url} (#{e.message}). Check that it " \
                       "runs and that Console can reach it at this URL."
  end

  # The Runs board and the Machines page read again and again. The Dispatcher keeps the check of each token for
  # 60 s, so their reads in one minute send the same token. Each other call sends a new token.
  def console_token(method, path)
    now = method == :get && path.match?(POLLED_PATH) ? Time.current.beginning_of_minute : Time.current
    Oauth::ConsoleToken.issue(user: @user, organization: @organization, now: now)
  end

  def parse(response)
    return {} if response.body.blank? && response.code.to_i == 204

    JSON.parse(response.body.to_s)
  rescue JSON::ParserError
    raise Unavailable, "The Dispatcher at #{@url} answered HTTP #{response.code} with no JSON. Check that the " \
                       "Dispatcher URL is the Dispatcher's private API."
  end
end
