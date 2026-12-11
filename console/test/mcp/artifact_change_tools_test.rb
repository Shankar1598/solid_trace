# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class McpArtifactChangeToolsTest < ActiveSupport::TestCase
  include McpTestHelper

  SESSION = "0b6c2f1e-6a51-4c8e-9a3d-0f6d1c2b3a41"
  SHOT = "6f1e3a5c-2b4d-4f6a-8c0e-3d5b7f9a1c4e"
  GONE = "2c3d4e5f-2b4d-4f6a-8c0e-3d5b7f9a1c4e"
  OTHER = "1a2b3c4d-2b4d-4f6a-8c0e-3d5b7f9a1c4e"

  setup do
    @admin = create(:user, name: "Ada")
    @uploader = create(:user, name: "Bob")
    @member = create(:user, name: "Cy")
    @acme = create(:organization, slug: "acme", name: "Acme")
    create(:organization_user, organization: @acme, user: @admin, role: :admin)
    create(:organization_user, organization: @acme, user: @uploader, role: :member)
    create(:organization_user, organization: @acme, user: @member, role: :member)
    @globex = create(:organization, slug: "globex")
    create(:organization_user, organization: @globex, user: @uploader, role: :member)
    artifact(SHOT, caption: "Cart page")
    artifact(GONE, deleted_at: Time.utc(2026, 11, 27, 3, 0, 0))
    artifact(OTHER, organization: @globex)
  end

  test "the uploader replaces the file with Markdown and the caption, and the answer is the changed Artifact with its link" do
    text = "# Flow report\n\nAll passed.\n"
    change = stub_request(:patch, "#{EventStore.base_url}/artifacts/#{SHOT}?user_id=#{@uploader.id}&caption=Flow%20report&text=1").with(body: text).to_return do
      Artifact.where(id: SHOT).update_all(caption: "Flow report", content_type: "text/markdown", byte_size: text.bytesize, changed_at: Time.utc(2026, 12, 11, 9),
                                          changed_by_user_id: @uploader.id)
      { status: 200, headers: { "Content-Type" => "application/json" }, body: "{}" }
    end

    got = call_tool(:update_artifact, user: @uploader, organization: "acme", id: SHOT.upcase, caption: "Flow report", text: text)

    assert_not got.error?, got.text
    assert_requested change
    assert_equal [ SHOT, "Flow report", "text/markdown", "2026-12-11T09:00:00.000Z", "Bob" ],
                 got.json["artifact"].values_at("id", "caption", "content_type", "changed_at", "changed_by")
    assert_equal "http://console.test/acme/artifacts/#{SHOT}", got.link
  end

  test "an Admin changes the caption of another person's Artifact, as the person EventStore records, and EventStore gets no body" do
    change = stub_request(:patch, "#{EventStore.base_url}/artifacts/#{SHOT}?user_id=#{@admin.id}&caption=").with(body: "").to_return do
      Artifact.where(id: SHOT).update_all(caption: nil, changed_at: Time.utc(2026, 12, 11, 9), changed_by_user_id: @admin.id)
      { status: 200, headers: { "Content-Type" => "application/json" }, body: "{}" }
    end

    got = call_tool(:update_artifact, user: @admin, organization: "acme", id: SHOT, caption: "")

    assert_not got.error?, got.text
    assert_requested change
    assert_equal [ "Bob", "Ada" ], got.json["artifact"].values_at("uploaded_by", "changed_by")
  end

  test "another member cannot change or delete the Artifact, and EventStore is not asked" do
    eventstore = stub_request(:any, %r{/artifacts/})

    [ call_tool(:update_artifact, user: @member, organization: "acme", id: SHOT, caption: "Mine"),
      call_tool(:delete_artifact, user: @member, organization: "acme", id: SHOT) ].each do |got|
      assert got.error?
      assert_equal "Only the person who uploaded this Artifact, or an Admin of Acme, can change or delete it.", got.text
    end
    assert_not_requested eventstore
  end

  test "an Artifact of another Organization, or an unknown id, is not found" do
    eventstore = stub_request(:any, %r{/artifacts/})

    [ OTHER, "not-an-id" ].each do |id|
      [ call_tool(:update_artifact, user: @uploader, organization: "acme", id: id, caption: "Mine"),
        call_tool(:delete_artifact, user: @uploader, organization: "acme", id: id) ].each do |got|
        assert got.error?, id
        assert_equal "No such Artifact. list_artifacts lists them.", got.text
      end
    end
    assert_not_requested eventstore
  end

  test "update_artifact refuses a deleted Artifact, a call with nothing to change and an empty text, before it asks EventStore" do
    eventstore = stub_request(:any, %r{/artifacts/})

    assert_equal "This Artifact is deleted, so it cannot change.", call_tool(:update_artifact, user: @uploader, organization: "acme", id: GONE, caption: "A").text
    assert_equal "Give caption, text, or both.", call_tool(:update_artifact, user: @uploader, organization: "acme", id: SHOT).text
    assert_equal "text is empty: give the Markdown or the HTML of the new file.", call_tool(:update_artifact, user: @uploader, organization: "acme", id: SHOT, text: "").text
    assert_not_requested eventstore
  end

  test "update_artifact gives EventStore's refusal" do
    stub_request(:patch, "#{EventStore.base_url}/artifacts/#{SHOT}?user_id=#{@uploader.id}&text=1").to_return(status: 409, body: { error: "Another Artifact of this Agent session has the same file. Send another file, or use the link of that Artifact." }.to_json)

    got = call_tool(:update_artifact, user: @uploader, organization: "acme", id: SHOT, text: "# Same\n")

    assert got.error?
    assert_equal "Another Artifact of this Agent session has the same file. Send another file, or use the link of that Artifact.", got.text
  end

  test "the uploader deletes the Artifact, as the person EventStore records, and the answer names the person" do
    delete = stub_request(:delete, "#{EventStore.base_url}/artifacts/#{SHOT}?user_id=#{@uploader.id}").to_return do
      Artifact.where(id: SHOT).update_all(deleted_at: Time.utc(2026, 12, 11, 9), deleted_by_user_id: @uploader.id)
      { status: 200, headers: { "Content-Type" => "application/json" }, body: "{}" }
    end

    got = call_tool(:delete_artifact, user: @uploader, organization: "acme", id: SHOT)

    assert_not got.error?, got.text
    assert_requested delete
    assert_equal [ "2026-12-11T09:00:00.000Z", "Bob" ], got.json["artifact"].values_at("deleted_at", "deleted_by")
    assert_equal "http://console.test/acme/artifacts/#{SHOT}", got.link
  end

  test "an Admin deletes another person's Artifact" do
    delete = stub_request(:delete, "#{EventStore.base_url}/artifacts/#{SHOT}?user_id=#{@admin.id}")
      .to_return(status: 200, headers: { "Content-Type" => "application/json" }, body: "{}")

    assert_not call_tool(:delete_artifact, user: @admin, organization: "acme", id: SHOT).error?
    assert_requested delete
  end

  test "update_artifact writes and delete_artifact is destructive, and the instructions name both" do
    tools = listed_tools(user: @member).index_by { |tool| tool[:name] }

    assert tools.key?("update_artifact")
    assert tools.key?("delete_artifact")
    assert_not McpTools::UpdateArtifact.read_only?
    assert McpTools::DeleteArtifact.annotations_value.destructive_hint
    assert_includes McpServer::INSTRUCTIONS, "update_artifact"
    assert_includes McpServer::INSTRUCTIONS, "delete_artifact"
  end

  private

  def artifact(id, organization: @acme, deleted_at: nil, caption: nil)
    Artifact.insert!({
      id: id, organization_id: organization.id, agent_session_id: SESSION, sha256: Digest::SHA256.hexdigest(id), caption: caption,
      content_type: "image/png", byte_size: 84, storage_key: "evidence/org=#{organization.id}/#{id}.png",
      uploaded_by_user_id: @uploader.id, created_at: Time.utc(2026, 11, 26, 10), deleted_at: deleted_at,
    })
  end
end
