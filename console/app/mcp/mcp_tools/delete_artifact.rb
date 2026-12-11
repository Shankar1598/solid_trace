# frozen_string_literal: true

module McpTools
  class DeleteArtifact < Base
    include ArtifactChangeTool

    description <<~TEXT.squish
      Deletes an Artifact of an Organization. EventStore deletes its file at once, and its page says when and by whom it was
      deleted. A delete cannot be undone. Only the person who uploaded the Artifact and the Admins of the Organization can
      delete it. A delete of a deleted Artifact changes nothing. The answer is the Artifact as get_artifact gives it, with
      deleted_at and deleted_by, and its link.
    TEXT
    destructive!
    takes_organization
    argument :id, ArtifactChangeTool::ID, required: true

    def run
      file = changeable_artifact
      EventStore.delete_artifact!(id: file.id, user_id: user.id)
      artifact_answer(file)
    end
  end
end
