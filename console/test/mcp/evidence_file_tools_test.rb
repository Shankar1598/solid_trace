# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

# list_evidence_files and get_evidence_file: an Organization's Evidence
# files by Agent session, as the Evidence files page shows them, and one
# file, with the text of a Markdown file. EventStore's answers are stubbed
# in the shape of its POST /api/:project_id/agent-sessions/by-id and GET
# /evidence/:id/content.
class McpEvidenceFileToolsTest < ActiveSupport::TestCase
  include McpTestHelper

  SESSION = "0b6c2f1e-6a51-4c8e-9a3d-0f6d1c2b3a41"
  LATER = "7d4e2a1b-6a51-4c8e-9a3d-0f6d1c2b3a41"
  SHOT = "6f1e3a5c-2b4d-4f6a-8c0e-3d5b7f9a1c4e"
  VIDEO = "9e1f3a5c-2b4d-4f6a-8c0e-3d5b7f9a1c4e"
  REPORT = "4c2d1e3f-2b4d-4f6a-8c0e-3d5b7f9a1c4e"
  GONE = "2c3d4e5f-2b4d-4f6a-8c0e-3d5b7f9a1c4e"
  OTHER = "1a2b3c4d-2b4d-4f6a-8c0e-3d5b7f9a1c4e"

  setup do
    @admin = create(:user, name: "Ada")
    @member = create(:user, name: "Bob")
    @acme = create(:organization, slug: "acme")
    create(:organization_user, organization: @acme, user: @admin, role: :admin)
    create(:organization_user, organization: @acme, user: @member, role: :member)
    @globex = create(:organization, slug: "globex")
    @agent = AgentSessionsSettings.turn_on(organization: @acme, user: @admin, entries: [ "github.com/acme/shop" ], confirmed: "1").project

    evidence(SHOT, caption: "Cart page", created_at: Time.utc(2026, 11, 26, 10, 0, 0))
    evidence(VIDEO, content_type: "video/webm", byte_size: 1000, created_at: Time.utc(2026, 11, 26, 11, 0, 0))
    # The newer file goes in first, so the rows are not stored in upload order.
    evidence(REPORT, session: LATER, content_type: "text/markdown", byte_size: 30, caption: "Flow report", created_at: Time.utc(2026, 11, 26, 12, 30, 0))
    evidence(GONE, session: LATER, created_at: Time.utc(2026, 11, 26, 9, 0, 0), deleted_at: Time.utc(2026, 11, 27, 3, 0, 0))
    evidence(OTHER, organization: @globex, content_type: "text/markdown", created_at: Time.utc(2026, 11, 26, 13, 0, 0))
    stub_request(:post, "#{EventStore.base_url}/api/#{@agent.id}/review-records/sessions")
      .to_return(status: 200, headers: { "Content-Type" => "application/json" },
                 body: { sessions: { LATER => { id: "r1", pr: "https://github.com/acme/shop/pull/7", round: 2 } } }.to_json)
  end

  # list_evidence_files

  test "list_evidence_files lists the files by Agent session, the newest upload first, each session's files in upload order" do
    facts = stub_sessions(sessions: [
      { id: LATER, title: "Group Evidence by session", user_id: @admin.id, repository: "github.com/acme/shop", folder: "/work/shop", run_id: "" },
      { id: SESSION, title: "", user_id: 0, repository: "", folder: "/work/shop", run_id: "run_42", project: "shop" }
    ])

    got = call_tool(:list_evidence_files, user: @member)

    assert_not got.error?
    assert_requested facts
    later, first = got.json["agent_sessions"]
    assert_equal [ LATER, SESSION ], [ later["session_id"], first["session_id"] ]
    assert_equal [ GONE, REPORT ], later["files"].pluck("id")
    assert_equal [ SHOT, VIDEO ], first["files"].pluck("id")
    assert_equal({ "id" => REPORT, "caption" => "Flow report", "content_type" => "text/markdown", "byte_size" => 30, "uploaded_by" => "Ada",
                   "created_at" => "2026-11-26T12:30:00.000Z", "deleted_at" => nil, "link" => "http://console.test/acme/evidence/#{REPORT}" },
      later["files"].last)
    assert_equal "2026-11-27T03:00:00.000Z", later["files"].first["deleted_at"]
    assert_equal "2026-11-26T12:30:00.000Z", later["newest_at"]
    assert_equal [ "Group Evidence by session", { "id" => @admin.id, "name" => "Ada" } ], later["session"].values_at("title", "person")
    assert_equal({ "id" => "run_42", "project" => "shop" }, first.dig("session", "run"))
    assert_equal({ "id" => "r1", "pr" => "https://github.com/acme/shop/pull/7", "round" => 2 }, later["review_record"])
    assert_nil first["review_record"]
    assert_equal "http://console.test/acme/agent_sessions/#{LATER}", later["link"]
    assert_equal false, got.json["more"]
    assert_equal true, got.json["review_records_known"]
    assert_equal({ "available" => true }, got.json["event_store"])
    assert_equal "http://console.test/acme/evidence", got.link
  end

  test "when EventStore cannot give the Review records, list_evidence_files says that a null review_record says nothing" do
    stub_sessions(sessions: [])
    stub_request(:post, "#{EventStore.base_url}/api/#{@agent.id}/review-records/sessions").to_return(status: 500, body: "{}")

    got = call_tool(:list_evidence_files, user: @member)

    assert_not got.error?
    assert_equal false, got.json["review_records_known"]
    assert_equal [ nil, nil ], got.json["agent_sessions"].pluck("review_record")
  end

  test "list_evidence_files lists 20 Agent sessions when no limit is given" do
    stub_sessions(sessions: [])
    21.times { |n| evidence(format("%08x-0000-4000-8000-000000000000", n), session: format("%08x-1111-4000-8000-000000000000", n)) }

    got = call_tool(:list_evidence_files, user: @member)

    assert_equal McpTools::ListEvidenceFiles::DEFAULT_LIMIT, got.json["agent_sessions"].size
    assert got.json["more"]
  end

  test "list_evidence_files takes a limit of Agent sessions, says that there are more, and refuses a limit out of its range" do
    stub_sessions(sessions: [])

    got = call_tool(:list_evidence_files, user: @member, limit: 1)

    assert_equal [ LATER ], got.json["agent_sessions"].pluck("session_id")
    assert got.json["more"]
    [ 0, 101 ].each do |limit|
      server = McpServer.build(user: @member, request_url: CONSOLE_URL)
      response = server.handle({ jsonrpc: "2.0", id: 1, method: "tools/call", params: { name: "list_evidence_files", arguments: { limit: limit } } })
      assert response[:error] || response.dig(:result, :isError), "limit #{limit}"
    end
  end

  test "list_evidence_files gives the next Agent sessions after next_before, and no next_before on the last page" do
    stub_sessions(sessions: [])

    first = call_tool(:list_evidence_files, user: @member, limit: 1)
    second = call_tool(:list_evidence_files, user: @member, limit: 1, before: first.json["next_before"])

    assert_equal [ LATER ], first.json["agent_sessions"].pluck("session_id")
    assert_equal [ SESSION ], second.json["agent_sessions"].pluck("session_id")
    assert_equal false, second.json["more"]
    assert_nil second.json["next_before"]
    assert_equal [ LATER ], call_tool(:list_evidence_files, user: @member, limit: 1, before: "").json["agent_sessions"].pluck("session_id")
  end

  test "list_evidence_files refuses a before that no answer gave" do
    server = McpServer.build(user: @member, request_url: CONSOLE_URL)
    response = server.handle({ jsonrpc: "2.0", id: 1, method: "tools/call", params: { name: "list_evidence_files", arguments: { before: "yesterday" } } })

    assert response.dig(:result, :isError)
    assert_match "before must be the next_before of an earlier list_evidence_files answer", response.dig(:result, :content, 0, :text)
  end

  test "when EventStore cannot answer, list_evidence_files still lists the files, with no facts of their sessions, and says why" do
    stub_request(:post, "#{EventStore.base_url}/api/#{@agent.id}/agent-sessions/by-id").to_raise(Errno::ECONNREFUSED)

    got = call_tool(:list_evidence_files, user: @member)

    assert_not got.error?
    assert_equal [ [ GONE, REPORT ], [ SHOT, VIDEO ] ], got.json["agent_sessions"].map { |session| session["files"].pluck("id") }
    assert_equal [ nil, nil ], got.json["agent_sessions"].pluck("session")
    assert_equal false, got.json.dig("event_store", "available")
    assert_match(/\AEventStore can't read the Agent sessions: /, got.json.dig("event_store", "error"))
  end

  test "list_evidence_files lists no file of another Organization" do
    stub_sessions(sessions: [])
    create(:organization_user, organization: @globex, user: @member, role: :member)

    got = call_tool(:list_evidence_files, user: @member, organization: "acme")

    assert_not_includes got.json["agent_sessions"].flat_map { |session| session["files"].pluck("id") }, OTHER
  end

  # get_evidence_file

  test "get_evidence_file answers a Markdown file's facts, its text and a link" do
    text = "# Flow report\n\n✓ passed\n"
    bytes = stub_content(REPORT, text)

    got = call_tool(:get_evidence_file, user: @member, id: REPORT.upcase)

    assert_not got.error?
    assert_requested bytes
    assert_equal [ REPORT, "Flow report", "text/markdown", LATER, "Ada", nil ],
      got.json["evidence_file"].values_at("id", "caption", "content_type", "agent_session_id", "uploaded_by", "deleted_at")
    assert_equal text, got.json["text"]
    assert_equal text.size, got.json["text_chars"]
    assert_nil got.json["next_text_from"]
    assert_equal "http://console.test/acme/evidence/#{REPORT}", got.link
  end

  test "get_evidence_file gives a long text in pages" do
    text = "é" * (McpTools::GetEvidenceFile::TEXT_CHARS + 5)
    EvidenceFile.where(id: REPORT).update_all(byte_size: text.bytesize)
    stub_content(REPORT, text)

    first = call_tool(:get_evidence_file, user: @member, id: REPORT).json
    last = call_tool(:get_evidence_file, user: @member, id: REPORT, text_from: first["next_text_from"]).json

    assert_equal [ McpTools::GetEvidenceFile::TEXT_CHARS, text.size, McpTools::GetEvidenceFile::TEXT_CHARS ],
      [ first["text"].size, first["text_chars"], first["next_text_from"] ]
    assert_equal [ "é" * 5, nil ], last.values_at("text", "next_text_from")
    past = call_tool(:get_evidence_file, user: @member, id: REPORT, text_from: text.size + 10).json
    assert_equal [ "", text.size, nil ], past.values_at("text", "text_chars", "next_text_from")
  end

  test "get_evidence_file stops a read that gives more bytes than the file has" do
    stub_content(REPORT, "a" * 31)

    got = call_tool(:get_evidence_file, user: @member, id: REPORT)

    assert got.error?
    assert_equal "EventStore is unavailable. Try again shortly.", got.text
  end

  test "get_evidence_file answers an image's facts and link only, and does not read its bytes" do
    bytes = stub_request(:get, %r{/evidence/.*/content})

    got = call_tool(:get_evidence_file, user: @member, id: SHOT)

    assert_not got.error?
    assert_not_requested bytes
    assert_equal [ "Cart page", "image/png" ], got.json["evidence_file"].values_at("caption", "content_type")
    assert_not got.json.key?("text")
    assert_equal "http://console.test/acme/evidence/#{SHOT}", got.link
  end

  test "get_evidence_file answers a deleted Markdown file's facts with the time it was deleted, and no text" do
    deleted = "3d4e5f6a-2b4d-4f6a-8c0e-3d5b7f9a1c4e"
    evidence(deleted, session: LATER, content_type: "text/markdown", deleted_at: Time.utc(2026, 11, 27, 3, 0, 0))
    bytes = stub_request(:get, %r{/evidence/.*/content})

    got = call_tool(:get_evidence_file, user: @member, id: deleted)

    assert_not got.error?
    assert_not_requested bytes
    assert_equal "2026-11-27T03:00:00.000Z", got.json.dig("evidence_file", "deleted_at")
    assert_not got.json.key?("text")
  end

  test "get_evidence_file does not find a file of another Organization, also for a member of both, and does not ask EventStore" do
    create(:organization_user, organization: @globex, user: @member, role: :member)
    bytes = stub_request(:get, %r{/evidence/.*/content})

    [ OTHER, "not-an-id" ].each do |id|
      got = call_tool(:get_evidence_file, user: @member, organization: "acme", id: id)

      assert got.error?, id
      assert_equal "No such Evidence file. list_evidence_files lists them.", got.text
    end
    assert_not_requested bytes
  end

  test "get_evidence_file says so when EventStore cannot give the text" do
    stub_request(:get, "#{EventStore.base_url}/evidence/#{REPORT}/content").to_return(status: 404, body: "{}")

    got = call_tool(:get_evidence_file, user: @member, id: REPORT)

    assert got.error?
    assert_equal "EventStore is unavailable. Try again shortly.", got.text
  end

  test "someone who is not a member does not read the Organization's Evidence files" do
    outsider = create(:user, name: "Eve")
    create(:organization_user, organization: @globex, user: outsider, role: :admin)

    [ call_tool(:list_evidence_files, user: outsider, organization: "acme"), call_tool(:get_evidence_file, user: outsider, organization: "acme", id: SHOT) ].each do |got|
      assert got.error?
      assert_match "No Organization acme among yours", got.text
    end
  end

  test "the server lists both tools as read-only, and its instructions name them" do
    tools = listed_tools(user: @member).index_by { |tool| tool[:name] }

    assert tools.key?("list_evidence_files")
    assert tools.key?("get_evidence_file")
    assert McpTools::ListEvidenceFiles.read_only?
    assert McpTools::GetEvidenceFile.read_only?
    assert_includes McpServer::INSTRUCTIONS, "list_evidence_files"
    assert_includes McpServer::INSTRUCTIONS, "get_evidence_file"
  end

  private

  def evidence(id, organization: @acme, session: SESSION, content_type: "image/png", byte_size: 84, caption: nil, created_at: Time.current, deleted_at: nil)
    EvidenceFile.insert!({
      id: id, organization_id: organization.id, agent_session_id: session, sha256: Digest::SHA256.hexdigest(id), caption: caption,
      content_type: content_type, byte_size: byte_size, storage_key: "evidence/org=#{organization.id}/#{id}.png",
      uploaded_by_user_id: @admin.id, created_at: created_at, deleted_at: deleted_at,
    })
  end

  def stub_sessions(sessions:)
    stub_request(:post, "#{EventStore.base_url}/api/#{@agent.id}/agent-sessions/by-id")
      .to_return(status: 200, headers: { "Content-Type" => "application/json" }, body: { agent_sessions: sessions }.to_json)
  end

  def stub_content(id, text)
    stub_request(:get, "#{EventStore.base_url}/evidence/#{id}/content")
      .to_return(status: 200, headers: { "Content-Type" => "text/markdown", "Content-Length" => text.bytesize.to_s }, body: text)
  end
end
