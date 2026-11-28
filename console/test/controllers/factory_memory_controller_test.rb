# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

# The Factory memory page: the list with its Project filter and made
# MEMORY.md, the page of one file with its history, and add, edit and
# delete, through the Dispatcher's memory API with Console's factory token
# for the signed-in user. The Dispatcher's answers are stubbed in the shape
# of cli/dispatcherapi (MemoryList, Memory, MemoryVersion). With no
# Dispatcher URL each action is 404, and someone outside the Organization
# gets 404 with no call.
class FactoryMemoryControllerTest < ActionDispatch::IntegrationTest
  include IntegrationTestHelper

  DISPATCHER = "http://10.100.0.3:8080"


  setup do
    @organization = create(:organization, slug: "acme")
    @member = create(:user, name: "Bob")
    create(:organization_user, organization: @organization, user: @member, role: :member)
    create(:project, organization: @organization, name: "Shop", slug: "shop")
    create(:project, organization: @organization, name: "Admin", slug: "admin")
    create(:project, organization: create(:organization, slug: "theirs"), name: "Secret", slug: "secret")
    InstanceSetting.current.update!(dispatcher_url: DISPATCHER)
  end

  def inertia
    { "X-Inertia" => "true", "X-Inertia-Version" => ViteRuby.digest }
  end

  def run_writer
    { kind: "run", run_id: "run_1", execution_id: "x1" }
  end

  def file(name, project: "shop", version: 1, text: nil, two_writers: false)
    { project: project, name: name, description: "Run make dbz first", version: version, hash: "h#{version}", text: text,
      added_at: "2026-11-27T10:00:00Z", added_by: run_writer, changed_at: "2026-11-28T10:00:00Z", changed_by: run_writer,
      two_writers: two_writers }.compact
  end

  def version(number, text: "x", deleted: false)
    { project: "shop", name: "db.md", version: number, deleted: deleted || nil, text: deleted ? nil : text, hash: "h#{number}",
      written_at: "2026-11-28T10:00:00Z", writer: run_writer, base_version: number - 1 }.compact
  end

  def stub_dispatcher(method, path, body: {}, status: 200, error: nil, request: nil)
    stub = stub_request(method, "#{DISPATCHER}/api/v1#{path}")
    stub = stub.with { |sent| JSON.parse(sent.body) == request } if request
    stub.to_return(status: status, headers: { "Content-Type" => "application/json" }, body: (error ? { error: error } : body).to_json)
  end

  def props(path, component)
    get path, headers: inertia
    assert_response :success
    assert_equal component, response.parsed_body["component"]
    response.parsed_body["props"]
  end

  def as_member?(request)
    token = Oauth::ConsoleToken.find_live(request.headers["Authorization"].to_s.delete_prefix("Bearer "))
    token && token.user == @member && token.organization == @organization
  end

  test "the list has each file of the Organization's Projects, and the Projects of the filter, with the member's token" do
    stub_dispatcher(:get, "/memory", body: { files: [ file("db.md", two_writers: true), file("ci.md", project: "admin") ] })
    sign_in_as(@member)

    view = props("/acme/factory_memory", "FactoryMemory/Index")["factory_memory"]

    assert_requested(:get, "#{DISPATCHER}/api/v1/memory") { |request| as_member?(request) }
    assert_equal [ [ "shop", "db.md", true ], [ "admin", "ci.md", false ] ], view["files"].map { |f| f.values_at("project", "name", "two_writers") }
    assert_equal "run_1", view["files"].first.dig("changed_by", "run_id")
    assert_equal [ "Admin", "Shop" ], view["projects"].map { |p| p["name"] }
    assert_nil view["filter"]
    assert_nil view["index"]
    assert_equal "/acme/factory_memory", view["create_path"]
  end

  test "the filter asks for the Project's files and gives its made MEMORY.md" do
    asked = stub_dispatcher(:get, "/memory?project=shop", body: { files: [ file("db.md") ], index: "- [db.md](db.md) — Run make dbz first\n" })
    sign_in_as(@member)

    view = props("/acme/factory_memory?project=shop", "FactoryMemory/Index")["factory_memory"]

    assert_requested asked
    assert_equal "shop", view["filter"]
    assert_equal "- [db.md](db.md) — Run make dbz first\n", view["index"]
  end

  test "the list shows what the Dispatcher says when it does not answer" do
    stub_request(:get, "#{DISPATCHER}/api/v1/memory").to_timeout
    sign_in_as(@member)

    view = props("/acme/factory_memory", "FactoryMemory/Index")["factory_memory"]

    assert_equal [], view["files"]
    assert_match "did not answer in time", view["error"]
  end

  test "a file's page has its text and its history, and opens the version of the URL" do
    stub_dispatcher(:get, "/projects/shop/memory/db%20notes.md",
      body: { current: file("db notes.md", version: 2, text: "two"), history: [ version(2, text: "two"), version(1, text: "one") ] })
    sign_in_as(@member)

    view = props("/acme/factory_memory/shop/db%20notes.md?version=1", "FactoryMemory/Show")["memory_file"]

    assert_equal "db notes.md", view["name"]
    assert_equal({ "name" => "Shop", "slug" => "shop" }, view["project"])
    assert_equal "two", view.dig("current", "text")
    assert_equal [ [ 2, "two" ], [ 1, "one" ] ], view["history"].map { |v| v.values_at("version", "text") }
    assert_equal 1, view["version"]
    assert_equal "/acme/factory_memory/shop/db%20notes.md", view["path"]
    assert_equal "/acme/factory_memory?project=shop", view["list_path"]
  end

  test "a deleted file's page has no current version and keeps the history; a name the Project never had is 404" do
    stub_dispatcher(:get, "/projects/shop/memory/db.md", body: { current: nil, history: [ version(2, deleted: true), version(1) ] })
    stub_dispatcher(:get, "/projects/shop/memory/none.md", status: 404, error: "the Factory memory of shop has no file \"none.md\"")
    sign_in_as(@member)

    view = props("/acme/factory_memory/shop/db.md?version=x", "FactoryMemory/Show")["memory_file"]
    assert_nil view["current"]
    assert_equal [ true, nil ], view["history"].map { |v| v["deleted"] }
    assert_nil view["version"]

    get "/acme/factory_memory/shop/none.md", headers: inertia
    assert_response :not_found
  end

  test "add sends the name and text, and goes to the new file's page" do
    stub_dispatcher(:post, "/projects/shop/memory", status: 201, request: { "name" => "db.md", "text" => "Run make dbz." },
      body: { current: file("db.md", text: "Run make dbz."), history: [ version(1) ] })
    sign_in_as(@member)

    post "/acme/factory_memory", params: { project: "shop", name: "db.md", text: "Run make dbz." }

    assert_requested(:post, "#{DISPATCHER}/api/v1/projects/shop/memory") { |request| as_member?(request) }
    assert_redirected_to "/acme/factory_memory/shop/db.md"
    assert_equal "Added db.md.", flash[:notice]
  end

  test "add shows the Dispatcher's refusal of a name that exists, of a Project with no Factory settings, and of a bad name" do
    stub_dispatcher(:get, "/memory?project=shop", body: { files: [], index: "" })
    sign_in_as(@member)
    {
      409 => "the Factory memory of shop has a file db.md: change it instead",
      422 => "shop has no Factory settings",
      400 => "a memory file name ends in .md",
    }.each do |status, error|
      stub_dispatcher(:post, "/projects/shop/memory", status: status, error: error)

      post "/acme/factory_memory", params: { project: "shop", name: "db.md", text: "x" }, headers: inertia

      assert_redirected_to "/acme/factory_memory?project=shop"
      follow_redirect!(headers: inertia)
      assert_equal error.upcase_first, response.parsed_body.dig("props", "errors", "memory")
    end
  end

  test "edit sends the text as a new version by the member, and goes back to the file" do
    stub_dispatcher(:put, "/projects/shop/memory/db.md", request: { "text" => "Run make dbz, then make test." },
      body: { current: file("db.md", version: 2), history: [ version(2), version(1) ] })
    sign_in_as(@member)

    patch "/acme/factory_memory/shop/db.md", params: { text: "Run make dbz, then make test." }

    assert_requested(:put, "#{DISPATCHER}/api/v1/projects/shop/memory/db.md") { |request| as_member?(request) }
    assert_redirected_to "/acme/factory_memory/shop/db.md"
    assert_equal "Saved db.md.", flash[:notice]
  end

  test "edit shows a refusal of a text over the limits, and an edit of a file that is gone is 404" do
    stub_dispatcher(:put, "/projects/shop/memory/db.md", status: 400, error: "a memory file is at most 65536 bytes")
    stub_dispatcher(:put, "/projects/shop/memory/gone.md", status: 404, error: "no file")
    stub_dispatcher(:get, "/projects/shop/memory/db.md", body: { current: file("db.md", text: "x"), history: [ version(1) ] })
    sign_in_as(@member)

    patch "/acme/factory_memory/shop/db.md", params: { text: "x" * 70_000 }, headers: inertia
    assert_redirected_to "/acme/factory_memory/shop/db.md"
    follow_redirect!(headers: inertia)
    assert_equal "A memory file is at most 65536 bytes", response.parsed_body.dig("props", "errors", "memory")

    patch "/acme/factory_memory/shop/gone.md", params: { text: "x" }
    assert_response :not_found
  end

  test "delete deletes the file and goes to the Project's list; a Dispatcher that does not answer is an alert" do
    stub_dispatcher(:delete, "/projects/shop/memory/db.md",
      body: { current: nil, history: [ version(2, deleted: true), version(1) ] })
    sign_in_as(@member)

    delete "/acme/factory_memory/shop/db.md"

    assert_requested(:delete, "#{DISPATCHER}/api/v1/projects/shop/memory/db.md") { |request| as_member?(request) }
    assert_redirected_to "/acme/factory_memory?project=shop"
    assert_equal "Deleted db.md. Its history stays.", flash[:notice]

    stub_request(:delete, "#{DISPATCHER}/api/v1/projects/shop/memory/db.md").to_timeout
    delete "/acme/factory_memory/shop/db.md"
    assert_redirected_to "/acme/factory_memory/shop/db.md"
    assert_match "The Dispatcher did not save the Factory memory: ", flash[:alert]
  end

  test "each action is 404 with no Dispatcher URL" do
    InstanceSetting.current.update!(dispatcher_url: nil)
    sign_in_as(@member)

    get "/acme/factory_memory", headers: inertia
    assert_response :not_found
    get "/acme/factory_memory/shop/db.md", headers: inertia
    assert_response :not_found
    post "/acme/factory_memory", params: { project: "shop", name: "db.md", text: "x" }
    assert_response :not_found
    patch "/acme/factory_memory/shop/db.md", params: { text: "x" }
    assert_response :not_found
    delete "/acme/factory_memory/shop/db.md"
    assert_response :not_found
  end

  test "a member of another Organization gets 404 for each action, and a Project of another Organization is 404, with no call" do
    stranger = create(:user)
    create(:organization_user, organization: Organization.find_by!(slug: "theirs"), user: stranger, role: :admin)
    sign_in_as(stranger)

    get "/acme/factory_memory", headers: inertia
    assert_response :not_found
    get "/acme/factory_memory/shop/db.md", headers: inertia
    assert_response :not_found
    post "/acme/factory_memory", params: { project: "shop", name: "db.md", text: "x" }
    assert_response :not_found
    patch "/acme/factory_memory/shop/db.md", params: { text: "x" }
    assert_response :not_found
    delete "/acme/factory_memory/shop/db.md"
    assert_response :not_found

    sign_in_as(@member)
    get "/acme/factory_memory?project=secret", headers: inertia
    assert_response :not_found
    get "/acme/factory_memory/secret/db.md", headers: inertia
    assert_response :not_found
    delete "/acme/factory_memory/secret/db.md"
    assert_response :not_found

    assert_not_requested :any, %r{#{DISPATCHER}}
  end
end
