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

  # project_id is the id of the Organization's Project of the slug project,
  # unless a test gives it.
  def file(name, project: "shop", project_id: nil, version: 1, text: nil, two_writers: false)
    project_id ||= @organization.projects.find_by(slug: project)&.id.to_s
    { project: project, project_id: project_id, name: name, description: "Run make dbz first", version: version,
      hash: "h#{version}", text: text,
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

  test "the list has each file of the Organization's Projects with its page, and the Projects of the filter, with the member's token" do
    # gone: a Project deleted in Console, whose Factory settings stay in the Dispatcher. old.md: of a deleted
    # Project whose slug the Project shop took. ci.md: of admin, which had the slug ops when the Dispatcher saw it.
    stub_dispatcher(:get, "/memory", body: { files: [ file("db.md", two_writers: true), file("ci.md", project: "ops", project_id: Project.find_by!(slug: "admin").id.to_s),
                                                      file("old.md", project: "gone", project_id: "999999"), file("old.md", project: "shop", project_id: "999998") ] })
    sign_in_as(@member)

    view = props("/acme/factory_memory", "FactoryMemory/Index")["factory_memory"]

    assert_requested(:get, "#{DISPATCHER}/api/v1/memory") { |request| as_member?(request) }
    assert_equal [ [ "shop", "db.md", true, "/acme/factory_memory/shop/db.md" ], [ "admin", "ci.md", false, "/acme/factory_memory/admin/ci.md" ] ],
      view["files"].map { |f| f.values_at("project", "name", "two_writers", "path") }
    assert_equal "run_1", view["files"].first.dig("changed_by", "run_id")
    assert_equal [ "Admin", "Shop" ], view["projects"].map { |p| p["name"] }
    assert_nil view["filter"]
    assert_nil view["index"]
    assert_equal "/acme/factory_memory", view["list_path"]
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
    assert_equal [ [ 2, "two", "/acme/factory_memory/shop/db%20notes.md?version=2" ], [ 1, "one", "/acme/factory_memory/shop/db%20notes.md?version=1" ] ],
      view["history"].map { |v| v.values_at("version", "text", "path") }
    assert_equal 1, view["version"]
    assert_equal false, view["older_versions"]
    assert_equal "/acme/factory_memory/shop/db%20notes.md", view["path"]
    assert_equal "/acme/factory_memory", view["list_path"]
    assert_equal "/acme/factory_memory?project=shop", view["project_list_path"]
  end

  test "a file's page says when the file has versions older than the history that the Dispatcher gives" do
    stub_dispatcher(:get, "/projects/shop/memory/db.md",
      body: { current: file("db.md", version: 101, text: "x"), history: [ version(101), version(100) ], older_versions: true })
    sign_in_as(@member)

    assert props("/acme/factory_memory/shop/db.md", "FactoryMemory/Show").dig("memory_file", "older_versions")
  end

  test "a browser's request of a file's URL, which ends in .md, gets the page" do
    stub_dispatcher(:get, "/projects/shop/memory/db.md", body: { current: file("db.md", text: "x"), history: [ version(1) ] })
    sign_in_as(@member)

    # The page's Vite tags with no entries, so that the test does not build the frontend.
    ViteRuby.instance.manifest.stub(:resolve_entries, { scripts: [], imports: [], stylesheets: [] }) do
      get "/acme/factory_memory/shop/db.md"
    end

    assert_response :success
    assert_equal "text/html", response.media_type
    page = Nokogiri::HTML(response.body).at_css("[data-page]")
    assert_equal "FactoryMemory/Show", JSON.parse(page["data-page"].start_with?("{") ? page["data-page"] : page.text)["component"]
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

  test "add shows the Dispatcher's refusal of a name that exists, of a Project with no Factory settings, of a bad name, and of a Project that it does not have" do
    stub_dispatcher(:get, "/memory?project=shop", body: { files: [], index: "" })
    sign_in_as(@member)
    {
      409 => "the Factory memory of shop has a file db.md: change it instead",
      422 => "shop has no Factory settings",
      400 => "a memory file name ends in .md",
      404 => "no Project shop",
    }.each do |status, error|
      stub_dispatcher(:post, "/projects/shop/memory", status: status, error: error)

      post "/acme/factory_memory", params: { project: "shop", name: "db.md", text: "x" }, headers: inertia

      assert_redirected_to "/acme/factory_memory?project=shop"
      follow_redirect!(headers: inertia)
      assert_equal error.upcase_first, response.parsed_body.dig("props", "errors", "memory")
    end
  end

  # Console has no path for such a name: it goes to the Dispatcher, which says what is wrong.
  [ "", "notes/db.md" ].each do |name|
    test "add of the name #{name.inspect} shows the Dispatcher's refusal as the form's error" do
      error = "the name #{name.inspect} of a memory file must end in .md, such as testing.md"
      stub_dispatcher(:post, "/projects/shop/memory", status: 400, error: error)
      stub_dispatcher(:get, "/memory?project=shop", body: { files: [], index: "" })
      sign_in_as(@member)

      post "/acme/factory_memory", params: { project: "shop", name: name, text: "x" }, headers: inertia

      assert_redirected_to "/acme/factory_memory?project=shop"
      follow_redirect!(headers: inertia)
      assert_equal error.upcase_first, response.parsed_body.dig("props", "errors", "memory")
    end
  end

  test "edit sends the text and the version that the member opened as a new version by the member, and goes back to the file" do
    stub_dispatcher(:put, "/projects/shop/memory/db.md", request: { "text" => "Run make dbz, then make test.", "base_version" => 1 },
      body: { current: file("db.md", version: 2), history: [ version(2), version(1) ] })
    sign_in_as(@member)

    patch "/acme/factory_memory/shop/db.md", params: { text: "Run make dbz, then make test.", base_version: 1 }

    assert_requested(:put, "#{DISPATCHER}/api/v1/projects/shop/memory/db.md") { |request| as_member?(request) }
    assert_redirected_to "/acme/factory_memory/shop/db.md"
    assert_equal "Saved db.md.", flash[:notice]
  end

  test "edit shows a refusal of a text over the limits, of a file that changed since the member opened it, and of a file deleted since then" do
    stub_dispatcher(:get, "/projects/shop/memory/db.md", body: { current: file("db.md", version: 3, text: "x"), history: [ version(3), version(2), version(1) ] })
    stub_dispatcher(:get, "/projects/shop/memory/gone.md", body: { current: nil, history: [ version(2, deleted: true), version(1) ] })
    sign_in_as(@member)
    {
      [ "db.md", 400, "a memory file is at most 65536 bytes" ] => { text: "x" * 70_000 },
      [ "db.md", 409, "the file changed since you opened it: version 3 is current" ] => { text: "x", base_version: 2 },
      [ "gone.md", 404, "the Factory memory of shop has no file \"gone.md\"" ] => { text: "x" },
    }.each do |(name, status, error), params|
      stub_dispatcher(:put, "/projects/shop/memory/#{name}", status: status, error: error)

      patch "/acme/factory_memory/shop/#{name}", params: params, headers: inertia

      assert_redirected_to "/acme/factory_memory/shop/#{name}"
      follow_redirect!(headers: inertia)
      assert_equal "FactoryMemory/Show", response.parsed_body["component"]
      assert_equal error.upcase_first, response.parsed_body.dig("props", "errors", "memory")
    end
  end

  test "add and edit show a Dispatcher that fails or does not answer as the form's error, so that the form keeps its text" do
    stub_dispatcher(:get, "/memory?project=shop", body: { files: [], index: "" })
    stub_dispatcher(:get, "/projects/shop/memory/db.md", body: { current: file("db.md", text: "x"), history: [ version(1) ] })
    sign_in_as(@member)
    writes = [
      [ :post, "/projects/shop/memory", -> { post "/acme/factory_memory", params: { project: "shop", name: "db.md", text: "x" }, headers: inertia },
        "/acme/factory_memory?project=shop" ],
      [ :put, "/projects/shop/memory/db.md", -> { patch "/acme/factory_memory/shop/db.md", params: { text: "x" }, headers: inertia },
        "/acme/factory_memory/shop/db.md" ]
    ]
    writes.each do |method, path, write, back|
      {
        ->(stub) { stub.to_return(status: 500, headers: { "Content-Type" => "application/json" }, body: { error: "database is locked" }.to_json) } =>
          /\AThe Dispatcher did not save the Factory memory: database is locked\z/,
        ->(stub) { stub.to_timeout } => /\AThe Dispatcher did not save the Factory memory: The Dispatcher at .* did not answer in time/,
      }.each do |failure, why|
        failure.call(stub_request(method, "#{DISPATCHER}/api/v1#{path}"))

        write.call

        assert_redirected_to back
        follow_redirect!(headers: inertia)
        assert_match why, response.parsed_body.dig("props", "errors", "memory")
      end
    end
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
