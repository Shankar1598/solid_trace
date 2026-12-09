# frozen_string_literal: true

require "test_helper"

class SkillFeedbackNoteTest < ActiveSupport::TestCase
  test "a note's author must be a member of the report's Organization" do
    acme = create(:organization, slug: "acme")
    other = create(:organization, slug: "other")
    ann = create(:organization_user, organization: acme, user: create(:user, email: "ann@acme.test"))
    eve = create(:organization_user, organization: other, user: create(:user, email: "eve@other.test"))
    feedback = acme.skill_feedbacks.create!(organization_user: ann, skill: "open-pr", kind: "other", trigger: "agent", text: "x")

    note = feedback.notes.build(organization_user: eve, text: "Seen.")

    assert_not note.valid?
    assert_includes note.errors[:organization_user], "must belong to the Organization of the report"
    assert feedback.notes.build(organization_user: ann, text: "Seen.").valid?
  end
end
