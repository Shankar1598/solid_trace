# frozen_string_literal: true

class ProjectKeyPolicy < ApplicationPolicy
  def create?
    admin?
  end

  alias_method :rotate?, :create?
  alias_method :destroy?, :create?

  private

  def admin?
    record.project.organization.organization_users.find_by(user: user)&.admin? || false
  end
end
