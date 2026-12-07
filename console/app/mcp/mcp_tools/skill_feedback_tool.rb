# frozen_string_literal: true

module McpTools
  # What the Skill feedback tools share: a Skill feedback report as they
  # answer it. No Console page shows the reports, so their answers end with
  # no link.
  module SkillFeedbackTool
    private

    def feedback_json(feedback)
      session = feedback.agent_session_id
      {
        id: feedback.id, created_at: feedback.created_at.iso8601, person: person_json(feedback.organization_user),
        skill: feedback.skill, kind: feedback.kind, trigger: feedback.trigger, text: feedback.text, pr: feedback.pr,
        agent_session: session, agent_session_link: session && links.agent_session(feedback.organization, session),
        status: feedback.status, closed_at: feedback.closed_at&.iso8601,
        notes: feedback.notes.map { |note| { id: note.id, created_at: note.created_at.iso8601, person: person_json(note.organization_user), text: note.text } },
      }
    end

    def person_json(membership)
      membership.user&.then { |user| { id: user.id, name: user.name } }
    end
  end
end
