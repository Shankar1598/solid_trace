# frozen_string_literal: true

module McpTools
  # Stores a Skill feedback report as the user, in the Organization.
  class SubmitSkillFeedback < Base
    include SkillFeedbackTool

    description <<~TEXT.squish
      Sends a Skill feedback report: an output of a skill (such as a PR body from open-pr, a review or a plan) did not
      help the person who read it. Every member of the Organization can read the reports with list_skill_feedback, to
      improve the skills. The skill-feedback skill says when to send one. Write text so that the author of the skill can
      act on it, in three parts: what the output said, what the reader needed, and what you had to add. trigger is person
      when a person typed /solidtrace:skill-feedback or asked you to send feedback, and agent when you send it by
      yourself. agent_session is your Agent session id: in Claude Code, `echo $CLAUDE_CODE_SESSION_ID` in Bash gives it.
      Console does not check that the PR or the Agent session exists. The answer is the stored report, as
      list_skill_feedback gives a row.
    TEXT
    writes!
    takes_organization
    argument :skill, { type: "string", maxLength: SkillFeedback::SKILL_LENGTH,
                       description: "The full name of the skill that made the output, with its plugin prefix, such as solidtrace:open-pr. unknown when you cannot tell." },
             required: true
    argument :kind, { type: "string", enum: SkillFeedback::KINDS,
                      description: "missing_context: the output assumed something that the reader did not know. wrong_claim: it said something that is not true. " \
                                   "unclear_word: it used a word or a name that the reader did not know, or used it differently from GLOSSARY.md. " \
                                   "too_long: it had more than the reader needed. other: none of these." },
             required: true
    argument :trigger, { type: "string", enum: SkillFeedback::TRIGGERS,
                         description: "person: a person typed the command or asked for feedback. agent: you send it by yourself." },
             required: true
    argument :text, { type: "string", maxLength: SkillFeedback::TEXT_LENGTH,
                      description: "What the output said, what the reader needed, and what you had to add. At most #{SkillFeedback::TEXT_LENGTH} characters." },
             required: true
    argument :pr, { type: "string", description: "The URL of the PR that the output is about, if there is one." }
    argument :agent_session, { type: "string", description: "Your Agent session id, a UUID: $CLAUDE_CODE_SESSION_ID in Claude Code." }

    def run
      membership = organization.organization_users.find_by!(user: user)
      feedback = organization.skill_feedbacks.create!(
        organization_user: membership, skill: arguments[:skill].to_s, kind: arguments[:kind], trigger: arguments[:trigger],
        text: arguments[:text].to_s, pr: arguments[:pr], agent_session_id: arguments[:agent_session]
      )
      json({ skill_feedback: feedback_json(feedback) })
    end
  end
end
