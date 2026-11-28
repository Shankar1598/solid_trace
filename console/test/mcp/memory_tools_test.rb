# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

# list_memories, get_memory, create_memory, update_memory and delete_memory:
# the Factory memory of a Project, through the Dispatcher's memory API with
# Console's factory token for the user, and the memory in get_run. The
# Dispatcher's answers are stubbed in the shape of cli/dispatcherapi
# (MemoryList, Memory, MemoryVersion).
class McpMemoryToolsTest < ActiveSupport::TestCase
  include McpTestHelper

  DISPATCHER = "http://10.100.0.3:8080"
  TOOLS = %w[list_memories get_memory create_memory update_memory delete_memory].freeze

  setup do
    @user = create(:user)
    @acme = create(:organization, slug: "acme")
    create(:organization_user, organization: @acme, user: @user, role: :member)
    @checkout = create(:project, organization: @acme, name: "Checkout", slug: "checkout")
    @theirs = create(:project, organization: create(:organization, slug: "theirs"), slug: "secret")
    InstanceSetting.current.update!(dispatcher_url: DISPATCHER)
  end

  test "the five tools are listed only while the Factory is on" do
    assert_equal TOOLS, listed_tools.map { |tool| tool[:name] }.grep(/memor/).sort_by { |name| TOOLS.index(name) }

    InstanceSetting.current.update!(dispatcher_url: nil)

    assert_empty listed_tools.map { |tool| tool[:name] }.grep(/memor/)
  end

  test "a token with only mcp:read gets the two reads, and a token limited to a Project gets none" do
    read = McpServer.build(user: @user, request_url: CONSOLE_URL, read_only: true).handle(
      { jsonrpc: "2.0", id: 1, method: "tools/list", params: {} })[:result][:tools].map { |tool| tool[:name] }
    limited = McpServer.build(user: @user, request_url: CONSOLE_URL, project: @checkout).handle(
      { jsonrpc: "2.0", id: 1, method: "tools/list", params: {} })[:result][:tools].map { |tool| tool[:name] }

    assert_equal %w[get_memory list_memories], read.grep(/memor/).sort
    assert_empty limited.grep(/memor/)
  end

  test "list_memories lists the Organization's files with a link each, and links to the page" do
    shop = create(:project, organization: @acme, name: "Shop", slug: "shop")
    asked = stub_dispatcher(:get, "/memory", body: { files: [ file("db.md"), file("with space.md", project: "shop", project_id: shop.id.to_s) ] })

    got = call_tool(:list_memories, user: @user)

    assert_not got.error?
    assert_requested asked
    assert_equal [ "db.md", "with space.md" ], got.json["files"].map { |f| f["name"] }
    assert_equal [ "http://console.test/acme/factory_memory/checkout/db.md",
                   "http://console.test/acme/factory_memory/shop/with%20space.md" ], got.json["files"].map { |f| f["link"] }
    assert_equal({ "kind" => "run", "run_id" => "r1", "execution_id" => "x1" }, got.json["files"].first["changed_by"])
    assert_nil got.json["index"]
    assert_equal "http://console.test/acme/factory_memory", got.link
  end

  # The Dispatcher keeps the files of a Project that SolidTrace deleted, also when a new Project takes its slug.
  test "list_memories lists only the files of the Organization's current Factory Projects, as the page does" do
    stub_dispatcher(:get, "/memory", body: { files: [ file("db.md"), file("old.md", project: "checkout", project_id: "999999"),
                                                      file("gone.md", project: "gone", project_id: "999998") ] })

    got = call_tool(:list_memories, user: @user)

    assert_equal [ [ "checkout", "db.md" ] ], got.json["files"].map { |f| f.values_at("project", "name") }
  end

  test "list_memories with a Project asks for it, gives the made MEMORY.md, and keeps the filter in the link" do
    asked = stub_dispatcher(:get, "/memory?project=checkout", body: { files: [ file("db.md") ], index: "- [db.md](db.md) — Facts\n" })

    got = call_tool(:list_memories, user: @user, project: "checkout")

    assert_not got.error?
    assert_requested asked
    assert_equal "- [db.md](db.md) — Facts\n", got.json["index"]
    assert_equal "http://console.test/acme/factory_memory?project=checkout", got.link
  end

  test "get_memory gives the file and its history, newest first, and links to the file's page" do
    asked = stub_dispatcher(:get, "/projects/checkout/memory/db.md",
      body: { current: file("db.md", version: 2, text: "two"), history: [ version("db.md", 2, text: "two"), version("db.md", 1, text: "one") ] })

    got = call_tool(:get_memory, user: @user, project: "checkout", name: "db.md")

    assert_not got.error?
    assert_requested asked
    assert_equal "two", got.json.dig("current", "text")
    assert_equal [ [ 2, "two" ], [ 1, "one" ] ], got.json["history"].map { |v| v.values_at("version", "text") }
    assert_equal "http://console.test/acme/factory_memory/checkout/db.md", got.link
  end

  test "get_memory of a file with a space escapes the name in the request and in the link" do
    asked = stub_dispatcher(:get, "/projects/checkout/memory/my%20file.md", body: { current: nil, history: [ version("my file.md", 1, deleted: true) ] })

    got = call_tool(:get_memory, user: @user, project: "checkout", name: "my file.md")

    assert_not got.error?
    assert_requested asked
    assert_nil got.json["current"]
    assert_equal "http://console.test/acme/factory_memory/checkout/my%20file.md", got.link
  end

  test "create_memory posts the name and the text, and answers with the file" do
    asked = stub_dispatcher(:post, "/projects/checkout/memory", status: 201,
      body: { current: file("a.md", version: 1, text: "A"), history: [ version("a.md", 1, text: "A", person: true) ] },
      request: { "name" => "a.md", "text" => "A" })

    got = call_tool(:create_memory, user: @user, project: "checkout", name: "a.md", text: "A")

    assert_not got.error?
    assert_requested asked
    assert_equal({ "kind" => "person", "person" => { "id" => "7", "name" => "Ana" } }, got.json["history"].first["writer"])
    assert_equal "http://console.test/acme/factory_memory/checkout/a.md", got.link
  end

  test "update_memory puts the text, and delete_memory deletes and answers with no current file" do
    put = stub_dispatcher(:put, "/projects/checkout/memory/a.md",
      body: { current: file("a.md", version: 2, text: "B"), history: [ version("a.md", 2, text: "B"), version("a.md", 1, text: "A") ] },
      request: { "text" => "B" })
    gone = stub_dispatcher(:delete, "/projects/checkout/memory/a.md",
      body: { current: nil, history: [ version("a.md", 3, deleted: true), version("a.md", 2, text: "B") ] })

    updated = call_tool(:update_memory, user: @user, project: "checkout", name: "a.md", text: "B")
    deleted = call_tool(:delete_memory, user: @user, project: "checkout", name: "a.md")

    assert_requested put
    assert_requested gone
    assert_equal 2, updated.json.dig("current", "version")
    assert_nil deleted.json["current"]
    assert_equal true, deleted.json["history"].first["deleted"]
    assert_equal [ "http://console.test/acme/factory_memory/checkout/a.md" ] * 2, [ updated.link, deleted.link ]
  end

  test "each request carries Console's factory token for the user in the Organization" do
    stub_dispatcher(:get, "/memory", body: { files: [] })

    call_tool(:list_memories, user: @user)

    assert_requested(:get, "#{DISPATCHER}/api/v1/memory") do |request|
      token = Oauth::ConsoleToken.find_live(request.headers["Authorization"].to_s.delete_prefix("Bearer "))
      token && token.user == @user && token.organization == @acme
    end
  end

  test "a Project of another Organization is refused by each tool, with no call to the Dispatcher" do
    { list_memories: {}, get_memory: { name: "a.md" }, create_memory: { name: "a.md", text: "A" },
      update_memory: { name: "a.md", text: "A" }, delete_memory: { name: "a.md" } }.each do |tool, arguments|
      got = call_tool(tool, user: @user, project: "secret", **arguments)

      assert got.error?, tool
      assert_match "No Project secret", got.text
    end
    assert_not_requested :any, /#{Regexp.escape(DISPATCHER)}/
  end

  test "an Organization that the user is not in is refused" do
    assert call_tool(:list_memories, user: @user, organization: "theirs").error?
    assert_not_requested :any, /#{Regexp.escape(DISPATCHER)}/
  end

  test "a refusal of the Dispatcher comes back as a tool error with its text, for each kind of refusal" do
    stub_dispatcher(:post, "/projects/checkout/memory", status: 409, error: "the Factory memory of checkout has a file a.md: change it instead")
    stub_dispatcher(:put, "/projects/checkout/memory/a.md", status: 404, error: "the Factory memory of checkout has no file \"a.md\"")
    stub_dispatcher(:delete, "/projects/checkout/memory/b.md", status: 422, error: "checkout has no Factory settings")
    stub_dispatcher(:get, "/projects/checkout/memory/MEMORY.md", status: 404, error: "no such file")

    created = call_tool(:create_memory, user: @user, project: "checkout", name: "a.md", text: "A")
    updated = call_tool(:update_memory, user: @user, project: "checkout", name: "a.md", text: "A")
    deleted = call_tool(:delete_memory, user: @user, project: "checkout", name: "b.md")
    read = call_tool(:get_memory, user: @user, project: "checkout", name: "MEMORY.md")

    assert_equal [ true ] * 4, [ created, updated, deleted, read ].map(&:error?)
    assert_match "change it instead", created.text
    assert_match "has no file", updated.text
    assert_match "no Factory settings", deleted.text
    assert_match "no such file", read.text
  end

  test "a Dispatcher that does not answer is a tool error" do
    stub_request(:get, "#{DISPATCHER}/api/v1/memory").to_timeout

    got = call_tool(:list_memories, user: @user)

    assert got.error?
    assert_match "did not answer in time", got.text
  end

  test "get_run has the versions that the Run wrote, with a link to each version on its file's page, while the Factory is on" do
    agent = create(:project, organization: @acme, name: "Agent sessions", slug: "agent-sessions", agent: true)
    stub_run(agent, "r1")
    asked = stub_dispatcher(:get, "/runs/r1", body: { id: "r1", memory: [ version("db.md", 1, text: nil), version("db.md", 2, text: nil) ] })

    got = call_tool(:get_run, user: @user, run: "r1")

    assert_not got.error?
    assert_requested asked
    assert_equal [ [ "db.md", 1 ], [ "db.md", 2 ] ], got.json["memory"].map { |v| v.values_at("name", "version") }
    assert_equal [ "http://console.test/acme/factory_memory/checkout/db.md?version=1",
                   "http://console.test/acme/factory_memory/checkout/db.md?version=2" ], got.json["memory"].map { |v| v["link"] }
    assert_equal "http://console.test/acme/runs/r1", got.link
  end

  test "get_run has an empty memory for a Run that wrote none or that the Dispatcher does not have, and null when it does not answer" do
    agent = create(:project, organization: @acme, name: "Agent sessions", slug: "agent-sessions", agent: true)
    %w[r1 r2 r3 r4].each { |id| stub_run(agent, id) }
    stub_dispatcher(:get, "/runs/r1", body: { id: "r1" })
    stub_dispatcher(:get, "/runs/r2", status: 404, error: "no such Run")
    stub_request(:get, "#{DISPATCHER}/api/v1/runs/r3").to_return(status: 500, body: { error: "boom" }.to_json)
    stub_request(:get, "#{DISPATCHER}/api/v1/runs/r4").to_timeout

    none, unknown, failed, silent = %w[r1 r2 r3 r4].map { |id| call_tool(:get_run, user: @user, run: id) }

    assert_equal [], none.json["memory"]
    assert_equal [], unknown.json["memory"]
    assert_not failed.error?
    assert_nil failed.json["memory"]
    assert_equal "boom", failed.json["memory_error"]
    assert_not silent.error?
    assert_nil silent.json["memory"]
    assert_match "did not answer in time", silent.json["memory_error"]
  end

  test "the server instructions name the memory tools only while the Factory is on" do
    on = McpServer.build(user: @user, request_url: CONSOLE_URL).instructions
    InstanceSetting.current.update!(dispatcher_url: nil)
    off = McpServer.build(user: @user, request_url: CONSOLE_URL).instructions

    TOOLS.each { |tool| assert_includes on, tool }
    TOOLS.each { |tool| assert_not_includes off, tool }
  end

  test "get_run has no memory with no Dispatcher URL, and calls no Dispatcher" do
    InstanceSetting.current.update!(dispatcher_url: nil)
    agent = create(:project, organization: @acme, name: "Agent sessions", slug: "agent-sessions", agent: true)
    stub_run(agent, "r1")

    got = call_tool(:get_run, user: @user, run: "r1")

    assert_not got.error?
    assert_not got.json.key?("memory")
  end

  private

  # The Agent Project's run events for Run id: one created event, in the state done.
  def stub_run(agent, id)
    stub_request(:get, "#{EventStore.base_url}/api/#{agent.id}/runs/#{id}")
      .to_return(status: 200, headers: { "Content-Type" => "application/json" },
                 body: { run: { "id" => id, "seq" => 1, "time" => "2026-11-15T11:00:00Z", "kind" => "created", "state" => "done" }, events: [] }.to_json)
  end

  # A stub of the Dispatcher's /api/v1 path. request is the JSON body that it must get.
  def stub_dispatcher(method, path, body: nil, status: 200, error: nil, request: nil)
    stub = stub_request(method, "#{DISPATCHER}/api/v1#{path}")
    stub = stub.with { |sent| JSON.parse(sent.body) == request } if request
    stub.to_return(status: status, headers: { "Content-Type" => "application/json" }, body: (error ? { error: error } : body).to_json)
  end

  def run_writer
    { kind: "run", run_id: "r1", execution_id: "x1" }
  end

  def person_writer
    { kind: "person", person: { id: "7", name: "Ana" } }
  end

  # project_id is the id of the Organization's Project of the slug project,
  # unless a test gives it.
  def file(name, project: "checkout", project_id: nil, version: 1, text: nil)
    project_id ||= @acme.projects.find_by(slug: project)&.id.to_s
    { project: project, project_id: project_id, name: name, description: "Facts", version: version, hash: "h#{version}", text: text,
      added_at: "2026-11-27T10:00:00Z", added_by: run_writer, changed_at: "2026-11-28T10:00:00Z", changed_by: run_writer,
      two_writers: false }.compact
  end

  def version(name, number, project: "checkout", text: "x", deleted: false, person: false)
    { project: project, name: name, version: number, deleted: deleted || nil, text: text, hash: deleted ? "" : "h#{number}",
      written_at: "2026-11-28T10:00:00Z", writer: person ? person_writer : run_writer, base_version: number - 1 }.compact
  end
end
