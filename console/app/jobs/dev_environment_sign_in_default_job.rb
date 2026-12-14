# frozen_string_literal: true

class DevEnvironmentSignInDefaultJob < ApplicationJob
  queue_as :default

  limits_concurrency to: 1, key: "dev_environment_sign_in_default", duration: 10.minutes, on_conflict: :discard

  def perform
    skipped = Set.new
    OrganizationUser.due_dev_environment_sign_in.includes(:user, :organization).find_each do |membership|
      next if skipped.include?(membership.organization_id)

      DevEnvironmentSignIn.new(user: membership.user, organization: membership.organization).turn_on_by_default
    rescue Dispatcher::Refused => e
      e.server_fault? ? skip(skipped, membership, e) : member_failed(membership, e)
    rescue Dispatcher::Unavailable => e
      skip(skipped, membership, e)
    rescue StandardError => e
      member_failed(membership, e)
    end
  end

  private

  def skip(skipped, membership, error)
    skipped << membership.organization_id
    Rails.logger.warn("Dev environment sign-in: skipped the Organization #{membership.organization.slug} " \
                      "until the next run: #{error.message}")
  end

  def member_failed(membership, error)
    Rails.logger.error("Dev environment sign-in of member #{membership.id}: #{error.class}: #{error.message}")
  end
end
