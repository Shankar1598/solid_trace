# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class MachinesControllerTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper
  include DispatcherMachinesHelper

  DISPATCHER = "http://10.100.0.3:8080"

  setup do
    @acme = create(:organization, slug: "acme", dispatcher_url: DISPATCHER)
    @member = create(:user, name: "Bob")
    create(:organization_user, organization: @acme, user: @member, role: :member)
    sign_in_as(@member)
  end

  def page(slug = "acme")
    get machines_path(org_slug: slug), headers: { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }
    assert_response :success
    assert_equal "Machines/Index", response.parsed_body["component"]
    response.parsed_body.dig("props", "machines")
  end

  test "a member gets the machines as the Dispatcher gives them, read with a token of the member" do
    stub_dispatcher_machines(DISPATCHER)

    view = page

    assert_equal "ok", view.dig("dispatcher", "state")
    assert_equal shared_machines, view["rows"]
    assert_nil view["runner_error"]
    assert_requested(:get, "#{DISPATCHER}/api/v1/machines", times: 1) do |request|
      token = Oauth::ConsoleToken.find_live(request.headers["Authorization"].to_s.delete_prefix("Bearer "))
      token && token.user == @member && token.organization == @acme
    end
  end

  test "the reads of one minute send the same token" do
    travel_to Time.utc(2026, 12, 22, 12, 0, 5)
    stub_dispatcher_machines(DISPATCHER)
    tokens = []
    WebMock.after_request { |request, _| tokens << request.headers["Authorization"] if request.uri.path == "/api/v1/machines" }

    page
    travel 5.seconds
    page

    assert_equal 2, tokens.size
    assert_equal 1, tokens.uniq.size
  ensure
    WebMock.reset_callbacks
  end

  test "the page keeps the machines of the Dispatcher and the error of its Runner" do
    stub_dispatcher_machines(DISPATCHER, runner_error: "connection refused")

    view = page

    assert_equal "ok", view.dig("dispatcher", "state")
    assert_equal shared_machines.pluck("vm"), view["rows"].pluck("vm")
    assert_equal "connection refused", view["runner_error"]
  end

  test "an older Dispatcher needs an upgrade" do
    stub_dispatcher_with_no_machines(DISPATCHER)

    view = page

    assert_equal({ "state" => "upgrade", "title" => "The Dispatcher needs an upgrade",
                   "message" => "The Dispatcher at #{DISPATCHER} is v0.36.0. " \
                                "This page needs the release with the Machines page, or a later one." }, view["dispatcher"])
    assert_empty view["rows"]
  end

  test "the page says why it has no machines when the Dispatcher does not answer or refuses the read" do
    stub_request(:get, "#{DISPATCHER}/api/v1/machines").to_timeout
    assert_equal "unreachable", page.dig("dispatcher", "state")

    stub_request(:get, "#{DISPATCHER}/api/v1/machines")
      .to_return(status: 503, headers: { "Content-Type" => "application/json" }, body: { error: "the token is not active" }.to_json)
    assert_equal "refused", page.dig("dispatcher", "state")
  end

  test "the page says that the Factory is off when the Organization has no Dispatcher URL" do
    @acme.update!(dispatcher_url: nil)

    assert_equal "off", page.dig("dispatcher", "state")
  end

  test "a person who is not a member of the Organization gets no machines" do
    create(:organization, slug: "theirs", dispatcher_url: DISPATCHER)

    get machines_path(org_slug: "theirs")

    assert_not response.successful?
    assert_not_requested :any, %r{\A#{Regexp.escape(DISPATCHER)}}
  end
end
