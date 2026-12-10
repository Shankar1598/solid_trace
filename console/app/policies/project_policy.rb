# frozen_string_literal: true

class ProjectPolicy < ApplicationPolicy
  def update?
    record.organization.organization_users.find_by(user: user)&.admin? || false
  end

  def destroy?
    update?
  end
end
