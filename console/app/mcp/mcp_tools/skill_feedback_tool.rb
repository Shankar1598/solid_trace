# frozen_string_literal: true

module McpTools
  # What submit_skill_feedback and list_skill_feedback share: a Skill
  # feedback report as both answer it. No Console page shows the reports, so
  # their answers end with no link.
  module SkillFeedbackTool
    private

    def feedback_json(feedback)
      session = feedback.agent_session_id
      {
        id: feedback.id, created_at: feedback.created_at.iso8601, person: feedback.user&.then { |user| { id: user.id, name: user.name } },
        skill: feedback.skill, kind: feedback.kind, trigger: feedback.trigger, text: feedback.text, pr: feedback.pr,
        agent_session: session, agent_session_link: session && links.agent_session(feedback.organization, session),
      }
    end
  end
end
