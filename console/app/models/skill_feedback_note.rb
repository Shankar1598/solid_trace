# frozen_string_literal: true

# A note that a member adds to a Skill feedback report with
# update_skill_feedback. No tool changes or deletes a note. A member who
# leaves keeps their notes.
class SkillFeedbackNote < ApplicationRecord
  belongs_to :skill_feedback
  belongs_to :organization_user

  normalizes :text, with: ->(value) { value.strip }

  validates :text, presence: true, length: { maximum: SkillFeedback::TEXT_LENGTH }
  validate :organization_user_must_be_of_the_organization

  private

  def organization_user_must_be_of_the_organization
    return if organization_user.blank? || skill_feedback.blank? || organization_user.organization_id == skill_feedback.organization_id

    errors.add(:organization_user, "must belong to the Organization of the report")
  end
end
