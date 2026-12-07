# frozen_string_literal: true

# A Skill feedback report (GLOSSARY): a member's agent sends it through the
# MCP server (submit_skill_feedback) when an output of a skill did not help
# the person who read it. Every member of the Organization reads them
# (list_skill_feedback). A member who leaves keeps their reports, as a
# Comment's author does. A report is open until a member closes it, and
# members add notes to it (update_skill_feedback).
class SkillFeedback < ApplicationRecord
  KINDS = %w[missing_context wrong_claim unclear_word too_long other].freeze
  # person: a person typed /solidtrace:skill-feedback or asked for feedback;
  # agent: the agent started the skill by itself.
  TRIGGERS = %w[person agent].freeze
  # closed_at gives the status: nil when open.
  STATUSES = %w[open closed].freeze
  SKILL_LENGTH = 100
  TEXT_LENGTH = 10_000
  # An Agent session id, as Claude Code makes it.
  SESSION_ID = /\A\h{8}-\h{4}-\h{4}-\h{4}-\h{12}\z/

  belongs_to :organization
  belongs_to :organization_user
  has_one :user, through: :organization_user
  has_many :notes, -> { order(:created_at, :id) }, class_name: "SkillFeedbackNote", dependent: :delete_all

  scope :with_status, ->(status) { status == "closed" ? where.not(closed_at: nil) : where(closed_at: nil) }

  normalizes :skill, :text, with: ->(value) { value.strip }
  normalizes :pr, with: ->(value) { value.strip.presence }
  normalizes :agent_session_id, with: ->(value) { value.strip.downcase.presence }

  validates :skill, presence: true, length: { maximum: SKILL_LENGTH }
  validates :kind, inclusion: { in: KINDS, message: "must be one of #{KINDS.join(', ')}" }
  validates :trigger, inclusion: { in: TRIGGERS, message: "must be one of #{TRIGGERS.join(', ')}" }
  validates :text, presence: true, length: { maximum: TEXT_LENGTH }
  validates :agent_session_id, format: { with: SESSION_ID, message: "must be an Agent session id (a UUID)" }, allow_nil: true
  validate :organization_user_must_be_of_the_organization

  def closed?
    closed_at.present?
  end

  def status
    closed? ? "closed" : "open"
  end

  # Closing a closed report keeps the time it was first closed, also when two
  # members close it at the same time.
  def close!
    self.class.where(id: id, closed_at: nil).update_all(closed_at: Time.current, updated_at: Time.current)
  end

  def reopen!
    update!(closed_at: nil)
  end

  private

  def organization_user_must_be_of_the_organization
    return if organization_user.blank? || organization_user.organization_id == organization_id

    errors.add(:organization_user, "must belong to the Organization of the report")
  end
end
