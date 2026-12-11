# frozen_string_literal: true

module McpTools
  module ArtifactChangeTool
    ID = { type: "string", description: "The Artifact's id, as list_artifacts gives it." }.freeze

    private

    def changeable_artifact
      file = organization.artifacts.find(arguments[:id].to_s.strip.downcase)
      return file if file.changeable_by?(user)

      raise ToolError, "Only the person who uploaded this Artifact, or an Admin of #{organization.name}, can change or delete it."
    end

    def artifact_answer(file)
      json({ artifact: file.reload.listed }.as_json, link: links.artifact(organization, file.id))
    end
  end
end
