# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class DispatcherTest < ActiveSupport::TestCase
  DISPATCHER = "http://10.100.0.3:8080/factory"

  setup do
    @organization = create(:organization, slug: "acme")
    @user = create(:user)
    @organization.organization_users.create!(user: @user, role: :member)
    @organization.update!(dispatcher_url: DISPATCHER)
    @dispatcher = Dispatcher.new(user: @user, organization: @organization)
  end

  test "a call goes under the URL's path, with the body as JSON and Console's factory token, and answers the JSON" do
    stop = stub_request(:post, "#{DISPATCHER}/api/v1/runs/r-1/stop")
      .with(body: { reason: "Stopped from Console" }.to_json,
            headers: { "Content-Type" => "application/json", "Accept" => "application/json" })
      .to_return(status: 200, body: { id: "r-1", state: "stopping" }.to_json)

    answer = @dispatcher.request(:post, "/api/v1/runs/r-1/stop", body: { reason: "Stopped from Console" })

    assert_equal({ "id" => "r-1", "state" => "stopping" }, answer)
    assert_requested(stop)
    assert_requested(:post, "#{DISPATCHER}/api/v1/runs/r-1/stop") do |request|
      token = Oauth::ConsoleToken.find_live(request.headers["Authorization"].delete_prefix("Bearer "))
      token && token.user == @user && token.organization == @organization
    end
  end

  test "an error status raises Refused with the Dispatcher's error text and status" do
    stub_request(:get, "#{DISPATCHER}/api/v1/projects")
      .to_return(status: 403, body: { error: "only an Admin of the Organization acme can do this" }.to_json)

    error = assert_raises(Dispatcher::Refused) { @dispatcher.request(:get, "/api/v1/projects") }

    assert_equal 403, error.status
    assert_equal "only an Admin of the Organization acme can do this", error.message
  end

  test "a 503 status answer is an error for any call but the status" do
    stub_request(:get, "#{DISPATCHER}/api/v1/runs").to_return(status: 503, body: { error: "down" }.to_json)

    assert_raises(Dispatcher::Refused) { @dispatcher.request(:get, "/api/v1/runs") }
  end

  # A real server, as WebMock does not see the host that Net::HTTP connects to.
  test "a Dispatcher URL with an IPv6 address connects to that address" do
    server = TCPServer.new("::1", 0)
    port = server.addr[1]
    answer = Thread.new do
      client = server.accept
      client.readpartial(4096)
      body = { id: "r-1" }.to_json
      client.write("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: #{body.bytesize}\r\n" \
                   "Connection: close\r\n\r\n#{body}")
      client.close
    end
    answer.report_on_exception = false
    WebMock.allow_net_connect!
    @organization.update!(dispatcher_url: "http://[::1]:#{port}")

    assert_equal({ "id" => "r-1" }, Dispatcher.new(user: @user, organization: @organization).request(:get, "/api/v1/runs/r-1"))
  ensure
    WebMock.disable_net_connect!
    answer&.join(1)
    server&.close
  end

  def with_silent_dispatcher
    server = TCPServer.new("127.0.0.1", 0)
    requests = Queue.new
    held = []
    listen = Thread.new do
      loop do
        client = server.accept
        held << client
        requests << client.readpartial(4096).lines.first.split.first
      end
    end
    listen.report_on_exception = false
    WebMock.allow_net_connect!
    @organization.update!(dispatcher_url: "http://127.0.0.1:#{server.addr[1]}")
    yield(lambda do
      sleep 0.1
      Array.new(requests.size) { requests.pop }
    end)
  ensure
    WebMock.disable_net_connect!
    listen&.kill
    held&.each(&:close)
    server&.close
  end

  # Net::HTTP sends a GET, PUT or DELETE again after a read timeout. A
  # write, and a call with the short limits, go once.
  test "after a read timeout a GET goes again, and a write or a call with the short limits does not" do
    with_silent_dispatcher do |sent|
      quick = { read_timeout: 0.3 }
      { [ :get, quick ] => %w[GET GET], [ :put, quick ] => %w[PUT], [ :delete, quick ] => %w[DELETE],
        [ :get, Dispatcher::SHORT.merge(quick) ] => %w[GET] }.each do |(method, limits), want|
        assert_raises(Dispatcher::Unavailable) do
          Dispatcher.new(user: @user, organization: @organization, limits: limits).request(method, "/api/v1/runs/r-1")
        end
        assert_equal want, sent.call, "#{method} with #{limits}"
      end
    end
  end

  test "the read of a Run for its page and get_run gives up after the short limits" do
    with_silent_dispatcher do |sent|
      started = Process.clock_gettime(Process::CLOCK_MONOTONIC)
      assert_raises(Dispatcher::Unavailable) { RunView.dispatcher_run(user: @user, organization: @organization, id: "r-1") }
      assert_in_delta Dispatcher::SHORT[:read_timeout], Process.clock_gettime(Process::CLOCK_MONOTONIC) - started, 1
      assert_equal %w[GET], sent.call
    end
  end

  # The Dispatcher keeps the answer of the token check of each token for 60 s.
  test "the reads of one user for one Organization in one minute send the same live token" do
    minute = Time.zone.local(2026, 12, 23, 10, 0, 0)

    first = travel_to(minute + 5.seconds) { sent_token(:get) }
    travel_to(minute + 59.seconds) do
      second = sent_token(:get)
      assert_equal first, second

      token = Oauth::ConsoleToken.find_live(second)
      assert_equal [ @user, @organization ], [ token&.user, token&.organization ]
    end

    assert_not_equal first, travel_to(minute + 60.seconds) { sent_token(:get) }
  end

  test "another user, and another Organization of the user, send other tokens" do
    ben = create(:user)
    @organization.organization_users.create!(user: ben, role: :member)
    beta = create(:organization, slug: "beta", dispatcher_url: DISPATCHER)
    beta.organization_users.create!(user: @user, role: :member)

    travel_to Time.zone.local(2026, 12, 23, 10, 0, 5) do
      tokens = [ [ @user, @organization ], [ ben, @organization ], [ @user, beta ] ].map do |user, organization|
        sent_token(:get, user: user, organization: organization)
      end

      assert_equal tokens.uniq, tokens
      assert_equal [ [ @user, @organization ], [ ben, @organization ], [ @user, beta ] ],
        tokens.map { |secret| Oauth::ConsoleToken.find_live(secret).then { |token| [ token.user, token.organization ] } }
    end
  end

  test "a write sends a fresh token, issued at the time of the write" do
    now = Time.zone.local(2026, 12, 23, 10, 0, 30)

    travel_to now do
      %i[post put delete].each do |method|
        assert_equal now, Oauth::ConsoleToken.find_live(sent_token(method)).issued_at, method.to_s
      end
    end
  end

  def sent_token(method, user: @user, organization: @organization)
    secret = nil
    url = "#{organization.dispatcher_url}/api/v1/runs"
    stub_request(method, url).to_return do |request|
      secret = request.headers["Authorization"].delete_prefix("Bearer ")
      { status: 200, body: "{}" }
    end
    Dispatcher.new(user: user, organization: organization).request(method, "/api/v1/runs")
    secret
  end

  test "with no Dispatcher URL the Organization is off, and a call raises Unavailable and sends nothing" do
    @organization.update!(dispatcher_url: nil)
    any = stub_request(:any, /.*/)

    error = assert_raises(Dispatcher::Unavailable) do
      Dispatcher.new(user: @user, organization: @organization).request(:get, "/api/v1/runs")
    end

    assert_not Dispatcher.on?(@organization)
    assert_equal "The Organization acme has no Dispatcher URL. An Instance admin sets it in Settings → Instance.",
      error.message
    assert_not_requested any
  end

  test "each Organization's calls go to its own Dispatcher URL" do
    beta = create(:organization, slug: "beta", dispatcher_url: "http://10.100.0.4:7610")
    beta.organization_users.create!(user: @user, role: :member)
    acme_runs = stub_request(:get, "#{DISPATCHER}/api/v1/runs").to_return(status: 200, body: { runs: [ "acme" ] }.to_json)
    beta_runs = stub_request(:get, "http://10.100.0.4:7610/api/v1/runs").to_return(status: 200, body: { runs: [ "beta" ] }.to_json)

    assert Dispatcher.on?(@organization)
    assert Dispatcher.on?(beta)
    assert_equal [ "acme" ], @dispatcher.request(:get, "/api/v1/runs")["runs"]
    assert_equal [ "beta" ], Dispatcher.new(user: @user, organization: beta).request(:get, "/api/v1/runs")["runs"]
    assert_requested acme_runs, times: 1
    assert_requested beta_runs, times: 1
  end

  test "the status call sends no token, so it works for a user who is not in the Organization" do
    other = create(:organization, dispatcher_url: DISPATCHER)
    stub_request(:get, "#{DISPATCHER}/api/v1/status")
      .to_return(status: 200, body: { version: "v1", solidtrace: { token_active: true } }.to_json)

    assert_equal "v1", Dispatcher.new(user: @user, organization: other).status["version"]
    assert_requested(:get, "#{DISPATCHER}/api/v1/status") { |request| !request.headers.key?("Authorization") }
  end

  test "Console makes no token for an Organization that the user is not in, and sends nothing" do
    other = create(:organization, dispatcher_url: DISPATCHER)
    any = stub_request(:any, /.*/)

    assert_raises(ArgumentError) { Dispatcher.new(user: @user, organization: other).request(:get, "/api/v1/runs") }
    assert_not_requested any
  end
end
