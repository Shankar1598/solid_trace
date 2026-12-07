# frozen_string_literal: true

module McpTools
  # Adds a note to a Skill feedback report as the user, closes it or opens
  # it again.
  class UpdateSkillFeedback < Base
    include SkillFeedbackTool

    description <<~TEXT.squish
      Adds a note to a Skill feedback report as you, closes it or opens it again, or does both in one call. id is the
      report's id from list_skill_feedback. Give note, status or both. A note stays: no tool changes or deletes it.
      Closing a closed report keeps the time it was first closed. The answer is the report, as list_skill_feedback gives
      a row.
    TEXT
    writes!
    takes_organization
    argument :id, { type: "integer", description: "The id of the report, from list_skill_feedback." }, required: true
    argument :note, { type: "string", maxLength: SkillFeedback::TEXT_LENGTH,
                      description: "A note to add to the report, as plain text. At most #{SkillFeedback::TEXT_LENGTH} characters." }
    argument :status, { type: "string", enum: SkillFeedback::STATUSES, description: "closed closes the report. open opens it again." }

    def run
      raise ToolError, "Give note, status or both." unless arguments.key?(:note) || arguments.key?(:status)
      raise ToolError, "Give note as text that is not blank." if arguments.key?(:note) && arguments[:note].to_s.strip.empty?

      feedback = organization.skill_feedbacks.find_by(id: arguments[:id]) ||
        raise(ToolError, "No Skill feedback report #{arguments[:id]} in #{organization.slug}. list_skill_feedback lists them.")
      membership = organization.organization_users.find_by!(user: user)

      SkillFeedback.transaction do
        feedback.notes.create!(organization_user: membership, text: arguments[:note].to_s) if arguments.key?(:note)
        feedback.update!(closed_at: arguments[:status] == "closed" ? feedback.closed_at || Time.current : nil) if arguments.key?(:status)
      end

      json({ skill_feedback: feedback_json(feedback.reload) })
    end
  end
end
