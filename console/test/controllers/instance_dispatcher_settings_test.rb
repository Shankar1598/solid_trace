# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class InstanceDispatcherSettingsTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper
  include TwoFactorTestHelper

  DISPATCHER = "http://10.100.0.3:8080"
  STATUS_URL = "#{DISPATCHER}/api/v1/status"

  setup do
    stub_request(:get, %r{/config\z}).to_return(status: 503)
    @organization = create(:organization, slug: "acme")
    @beta = create(:organization, slug: "beta")
    @instance_admin = create(:user, instance_admin: true)
    @organization.organization_users.create!(user: @instance_admin, role: :admin)
    @org_admin = create(:user)
    @organization.organization_users.create!(user: @org_admin, role: :admin)
  end

  test "the page has one row for each Organization, with its Dispatcher URLs" do
    @beta.update!(dispatcher_url: "http://10.100.0.4:7610", dispatcher_webhook_url: "https://beta.example.com")
    sign_in_as(@instance_admin)

    assert_equal [ { "slug" => "acme", "dispatcher_url" => nil, "dispatcher_webhook_url" => nil },
                   { "slug" => "beta", "dispatcher_url" => "http://10.100.0.4:7610",
                     "dispatcher_webhook_url" => "https://beta.example.com" } ],
      settings_page.dig("props", "settings", "organizations")
  end

  test "an Instance admin sets a URL for each Organization, and each Organization's factory_on follows its own" do
    @beta.organization_users.create!(user: @instance_admin, role: :member)
    sign_in_as(@instance_admin)

    save_dispatchers([ { slug: "acme", dispatcher_url: " http://10.100.0.3:8080/ ", dispatcher_webhook_url: "" },
                       { slug: "beta", dispatcher_url: "", dispatcher_webhook_url: "" } ])

    assert_redirected_to instance_settings_url(org_slug: @organization.slug)
    assert_equal [ DISPATCHER, nil ], [ @organization.reload.dispatcher_url, @beta.reload.dispatcher_url ]
    assert_equal true, settings_page.dig("props", "factory_on")
    get api_token_settings_url(org_slug: "beta"), headers: inertia
    assert_equal false, response.parsed_body.dig("props", "factory_on")

    save_dispatchers([ { slug: "beta", dispatcher_url: "http://10.100.0.4:7610" } ])
    assert_equal [ DISPATCHER, "http://10.100.0.4:7610" ], [ @organization.reload.dispatcher_url, @beta.reload.dispatcher_url ]
    get api_token_settings_url(org_slug: "beta"), headers: inertia
    assert_equal true, response.parsed_body.dig("props", "factory_on")
  end

  test "a visitor who is not signed in gets factory_on false, also with a Dispatcher URL" do
    @organization.update!(dispatcher_url: DISPATCHER)

    get login_url, headers: inertia

    assert_response :success
    assert_equal "Sessions/New", response.parsed_body["component"]
    assert_equal false, response.parsed_body.dig("props", "factory_on")
  end

  test "a URL with a path saves; a URL that is not http(s), or has a user or a query, is a form error on its row" do
    sign_in_as(@instance_admin)

    save_dispatchers([ { slug: "acme", dispatcher_url: "https://factory.example.com/dispatcher" } ])
    assert_equal "https://factory.example.com/dispatcher", @organization.reload.dispatcher_url

    [ "ftp://10.100.0.3", "10.100.0.3:8080", "http://admin:secret@10.100.0.3:8080", "http://10.100.0.3:8080/?a=1",
      "http://" ].each do |bad|
      save_dispatchers([ { slug: "acme", dispatcher_url: bad } ], headers: inertia)
      follow_redirect!(headers: inertia)
      assert_match "must be http:// or https://", response.parsed_body.dig("props", "errors", "acme.dispatcher_url").to_s, bad
      assert_equal "https://factory.example.com/dispatcher", @organization.reload.dispatcher_url, bad
    end
  end

  test "an Instance admin saves the Dispatcher's public webhook URL; a URL that is not http(s) is a form error" do
    sign_in_as(@instance_admin)

    save_dispatchers([ { slug: "acme", dispatcher_webhook_url: " https://factory.example.com/hooks/ " } ])

    assert_redirected_to instance_settings_url(org_slug: @organization.slug)
    assert_equal "https://factory.example.com/hooks", @organization.reload.dispatcher_webhook_url

    [ "ftp://factory.example.com", "factory.example.com", "https://user:pw@factory.example.com", "https://a.example/?x=1" ].each do |bad|
      save_dispatchers([ { slug: "acme", dispatcher_webhook_url: bad } ], headers: inertia)
      follow_redirect!(headers: inertia)
      assert_match "must be http:// or https://",
        response.parsed_body.dig("props", "errors", "acme.dispatcher_webhook_url").to_s, bad
      assert_equal "https://factory.example.com/hooks", @organization.reload.dispatcher_webhook_url, bad
    end

    save_dispatchers([ { slug: "acme", dispatcher_webhook_url: "" } ])
    assert_nil @organization.reload.dispatcher_webhook_url
  end

  test "an unknown slug is a form error, and then no row changes" do
    sign_in_as(@instance_admin)

    save_dispatchers([ { slug: "acme", dispatcher_url: DISPATCHER }, { slug: "nope", dispatcher_url: DISPATCHER } ],
      headers: inertia)
    follow_redirect!(headers: inertia)

    assert_equal "is not an Organization", response.parsed_body.dig("props", "errors", "nope.slug")
    assert_nil @organization.reload.dispatcher_url
  end

  test "an Organization admin who is not an Instance admin gets 403 and changes no URL" do
    @organization.update!(dispatcher_url: DISPATCHER)
    sign_in_as(@org_admin)

    save_dispatchers([ { slug: "acme", dispatcher_url: "http://198.51.100.92:8080",
                         dispatcher_webhook_url: "http://198.51.100.92:8080" } ])

    assert_response :forbidden
    assert_equal [ DISPATCHER, nil ], [ @organization.reload.dispatcher_url, @organization.dispatcher_webhook_url ]
  end

  test "the Organization's own settings do not change its Dispatcher URLs" do
    @organization.update!(dispatcher_url: DISPATCHER)
    sign_in_as(@org_admin)

    patch organization_url(org_slug: @organization.slug), params: { organization: {
      name: "Acme", dispatcher_url: "http://198.51.100.92:8080", dispatcher_webhook_url: "http://198.51.100.92:8080",
    } }

    assert_equal "Acme", @organization.reload.name
    assert_equal [ DISPATCHER, nil ], [ @organization.dispatcher_url, @organization.dispatcher_webhook_url ]
  end

  test "a member gets 403 and changes nothing, also when clearing it" do
    @organization.update!(dispatcher_url: DISPATCHER)
    member = create(:user)
    @organization.organization_users.create!(user: member, role: :member)
    sign_in_as(member)

    save_dispatchers([ { slug: "acme", dispatcher_url: "" } ])

    assert_response :forbidden
    assert_equal DISPATCHER, @organization.reload.dispatcher_url
  end

  test "with no Dispatcher URL, no factory part shows and Console calls no Dispatcher" do
    calls = stub_request(:any, /.*:8080/)
    sign_in_as(@instance_admin)

    page = settings_page

    assert_nil page.dig("props", "dispatchers")
    assert_nil page.dig("deferredProps")
    assert_equal false, page.dig("props", "factory_on")
    assert_nil dispatchers_prop
    assert_not_requested calls
  end

  test "the page shows at once, and loads each Dispatcher's status after it shows, once for each URL" do
    @organization.update!(dispatcher_url: DISPATCHER)
    create(:organization, slug: "third", dispatcher_url: DISPATCHER)
    @beta.update!(dispatcher_url: "http://10.100.0.4:7610")
    status = stub_request(:get, STATUS_URL).to_return(status: 200, headers: { "Content-Type" => "application/json" },
      body: { version: "v0.3.0", solidtrace: { url: "https://console.example.com", token_active: true } }.to_json)
    stub_request(:get, "http://10.100.0.4:7610/api/v1/status").to_return(status: 200,
      body: { version: "v0.4.0", solidtrace: { token_active: true } }.to_json)
    sign_in_as(@instance_admin)

    page = settings_page
    assert_not page["props"].key?("dispatchers")
    assert_equal [ "dispatchers" ], page.dig("deferredProps", "default")
    assert_not_requested status

    assert_equal({ "acme" => { "version" => "v0.3.0", "token_active" => true },
                   "beta" => { "version" => "v0.4.0", "token_active" => true },
                   "third" => { "version" => "v0.3.0", "token_active" => true } }, dispatchers_prop)
    assert_requested status, times: 1
  end

  test "an Instance admin who is not a member of an Organization sees its Dispatcher's status" do
    @beta.update!(dispatcher_url: DISPATCHER)
    stub_request(:get, STATUS_URL).to_return(status: 200, body: { version: "v0.3.0", solidtrace: { token_active: true } }.to_json)
    sign_in_as(@instance_admin)

    assert_equal({ "beta" => { "version" => "v0.3.0", "token_active" => true } }, dispatchers_prop)
  end

  test "a Dispatcher whose own token SolidTrace refuses shows that error" do
    @organization.update!(dispatcher_url: DISPATCHER)
    stub_request(:get, STATUS_URL).to_return(status: 503, body: {
      version: "v0.3.0", solidtrace: { url: "https://console.example.com", token_active: false,
                                       error: "SolidTrace refused the Dispatcher's token: the Admin left" },
    }.to_json)
    sign_in_as(@instance_admin)

    assert_equal({ "version" => "v0.3.0", "token_active" => false,
                   "token_error" => "SolidTrace refused the Dispatcher's token: the Admin left" }, dispatcher_prop)
  end

  test "the Dispatcher's token shows active only when token_active is exactly true" do
    @organization.update!(dispatcher_url: DISPATCHER)
    sign_in_as(@instance_admin)
    [ { token_active: "false" }, { token_active: "true" }, { token_active: 1 }, { token_active: "no" }, {} ].each do |solidtrace|
      WebMock.reset!
      stub_request(:get, %r{/config\z}).to_return(status: 503)
      stub_request(:get, STATUS_URL).to_return(status: 200, headers: { "Content-Type" => "application/json" },
        body: { version: "v0.3.0", solidtrace: solidtrace }.to_json)

      assert_equal({ "version" => "v0.3.0", "token_active" => false }, dispatcher_prop, solidtrace.inspect)
    end
  end

  test "a Dispatcher that does not answer gives a clear error on the page, not a 500" do
    @organization.update!(dispatcher_url: DISPATCHER)
    sign_in_as(@instance_admin)
    {
      -> { stub_request(:get, STATUS_URL).to_raise(Errno::ECONNREFUSED) } => "Console could not connect to the Dispatcher at #{DISPATCHER}",
      -> { stub_request(:get, STATUS_URL).to_raise(SocketError.new("getaddrinfo: Name or service not known")) } =>
        "Console could not connect to the Dispatcher at #{DISPATCHER}",
      -> { stub_request(:get, STATUS_URL).to_timeout } => "The Dispatcher at #{DISPATCHER} did not answer in time",
      -> { stub_request(:get, STATUS_URL).to_raise(Net::WriteTimeout) } =>
        "The Dispatcher at #{DISPATCHER} did not answer in time",
      -> { stub_request(:get, STATUS_URL).to_raise(Net::HTTPBadResponse.new("wrong status line")) } =>
        "The Dispatcher at #{DISPATCHER} did not answer with HTTP",
      -> { stub_request(:get, STATUS_URL).to_raise(Net::HTTPHeaderSyntaxError.new("wrong header line")) } =>
        "The Dispatcher at #{DISPATCHER} did not answer with HTTP",
      -> { stub_request(:get, STATUS_URL).to_raise(Zlib::DataError.new("incorrect header check")) } =>
        "The Dispatcher at #{DISPATCHER} did not answer with HTTP",
      -> { stub_request(:get, STATUS_URL).to_return(status: 502, body: "<html>Bad Gateway</html>") } =>
        "The Dispatcher at #{DISPATCHER} answered HTTP 502 with no JSON",
      -> { stub_request(:get, STATUS_URL).to_return(status: 200, body: "OK") } =>
        "The Dispatcher at #{DISPATCHER} answered HTTP 200 with no JSON",
      -> { stub_request(:get, STATUS_URL).to_return(status: 404, body: { error: "not found" }.to_json) } => "not found",
      -> { stub_request(:get, STATUS_URL).to_return(status: 500, body: "{}") } =>
        "The Dispatcher refused the request (HTTP 500).",
    }.each do |stub, message|
      WebMock.reset!
      stub_request(:get, %r{/config\z}).to_return(status: 503)
      stub.call

      error = dispatcher_prop&.fetch("error", nil)

      assert_response :success
      assert error.to_s.start_with?(message), "#{message.inspect} not at the start of #{error.inspect}"
    end
  end

  test "the full page shows also while the Dispatcher does not answer" do
    @organization.update!(dispatcher_url: DISPATCHER)
    stub_request(:get, STATUS_URL).to_timeout
    sign_in_as(@instance_admin)

    get instance_settings_url(org_slug: @organization.slug)

    assert_response :success
  end

  test "an Organization admin who is not an Instance admin cannot load the Dispatcher's status" do
    @organization.update!(dispatcher_url: DISPATCHER)
    status = stub_request(:get, STATUS_URL)
    sign_in_as(@org_admin)

    get instance_settings_url(org_slug: @organization.slug), headers: partial_headers

    assert_redirected_to root_url
    assert_not_requested status
  end

  private

  def save_dispatchers(rows, headers: {})
    put dispatchers_instance_settings_url(org_slug: @organization.slug), params: { organizations: rows }, headers: headers
  end

  def settings_page
    get instance_settings_url(org_slug: @organization.slug), headers: inertia
    assert_response :success
    response.parsed_body
  end

  def dispatchers_prop
    get instance_settings_url(org_slug: @organization.slug), headers: partial_headers
    assert_response :success
    response.parsed_body.dig("props", "dispatchers")
  end

  def dispatcher_prop
    dispatchers_prop&.fetch("acme")
  end

  def partial_headers
    inertia.merge("X-Inertia-Partial-Component" => "Settings/Instance", "X-Inertia-Partial-Data" => "dispatchers")
  end
end
