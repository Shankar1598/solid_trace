# frozen_string_literal: true

module McpTools
  class UpdateArtifact < Base
    include ArtifactChangeTool

    description <<~TEXT.squish
      Changes an Artifact of an Organization: its caption, its file, or both. The id and the link stay the same, so the link
      in a PR body shows the new file. text replaces the file with an HTML page when it starts with <!doctype html> or <html>,
      else with a Markdown file: a Markdown file is at most 1 MiB and an HTML page at most 8 MiB. To replace the file with an
      image or a video, run solidtrace artifact update LINK FILE. Only the person who uploaded the Artifact and the Admins of
      the Organization can change it. A deleted Artifact cannot change. The answer is the Artifact as get_artifact gives it,
      with changed_at (the time of this change) and changed_by (you), and its link.
    TEXT
    writes!
    takes_organization
    argument :id, ArtifactChangeTool::ID, required: true
    argument :caption, { type: "string",
                         description: "The new caption, at most 200 characters. An empty caption removes it. Left out: the caption stays." }
    argument :text, { type: "string",
                      description: "The new file: the text of a Markdown file, or the source of an HTML page. Left out: the file stays." }

    def run
      raise ToolError, "Give caption, text, or both." if arguments[:caption].nil? && arguments[:text].nil?
      raise ToolError, "text is empty: give the Markdown or the HTML of the new file." if arguments[:text] == ""

      file = changeable_artifact
      raise ToolError, "This Artifact is deleted, so it cannot change." if file.deleted?

      EventStore.change_artifact!(id: file.id, user_id: user.id, caption: arguments[:caption], text: arguments[:text])
      artifact_answer(file)
    end
  end
end
