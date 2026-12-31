# frozen_string_literal: true

class OrganizationUser < ApplicationRecord
  self.table_name = "organizations_users"

  include Discard::Model

  belongs_to :organization
  belongs_to :user
  enum :role, { member: 0, admin: 1 }

  has_many :comments, dependent: :restrict_with_error
  has_many :skill_feedbacks, dependent: :restrict_with_error
  has_many :skill_feedback_notes, dependent: :restrict_with_error
  has_many :assigned_issues, class_name: "Issue", foreign_key: :assignee_id, dependent: :restrict_with_error

  validates :user_id, uniqueness: { scope: :organization_id, message: "is already a member of this organization" }
  validates :role, presence: true
  validate :organization_must_have_at_least_one_admin

  scope :due_dev_environment_sign_in, lambda {
    kept.where(dev_environment_sign_in_off_at: nil)
      .joins(:organization).where.not(organizations: { dispatcher_url: [ nil, "" ] })
      .joins(:user).where(users: { invited: false })
      .where("NOT organizations.require_two_factor OR organizations_users.user_id IN (?)", User.with_two_factor.select(:id))
      .where.not(ApiToken.delivered_sign_ins.where("api_tokens.user_id = organizations_users.user_id")
                   .where("api_tokens.organization_id = organizations_users.organization_id").arel.exists)
  }

  after_discard :delete_api_tokens
  after_discard :close_test_runs

  after_discard { Oauth::Grant.where(user_id: user_id, organization_id: organization_id).revoke_all! }

  def admin?
    role == "admin"
  end

  private

  def delete_api_tokens
    ApiToken.where(user_id: user_id, organization_id: organization_id).delete_all
  end

  # So that a later invitation of the same person does not open the test runs again.
  def close_test_runs
    access = organization.test_runs_access - [ user.email.downcase ]
    organization.update_columns(test_runs_access: access) if access != organization.test_runs_access
  end

  def organization_must_have_at_least_one_admin
    return unless role_changed? && role_was == "admin"

    if organization.organization_users.where(role: "admin").where.not(id: id).kept.count.zero?
      errors.add(:role, "must have at least one admin in the organization")
    end
  end
end
