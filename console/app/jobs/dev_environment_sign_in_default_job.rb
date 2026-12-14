# frozen_string_literal: true

# Turns on "Sign in my Dev environments" for each member of an Organization
# with a Dispatcher who has no sign-in token and did not turn it off. Each
# member can start Runs, also Dev environments, which start from the CLI at
# the Dispatcher, so Console does not see the start. When no member is
# missing, a run is one query and no Dispatcher call.
class DevEnvironmentSignInDefaultJob < ApplicationJob
  queue_as :default

  limits_concurrency to: 1, key: "dev_environment_sign_in_default", duration: 10.minutes, on_conflict: :discard

  def perform
    skipped = Set.new
    DevEnvironmentSignIn.missing.includes(:user, :organization).find_each do |membership|
      next if skipped.include?(membership.organization_id)
      # The person can turn it off after the query; turn_on would clear that choice.
      next if membership.reload.dev_environment_sign_in_off_at

      DevEnvironmentSignIn.new(user: membership.user, organization: membership.organization).turn_on
    rescue Dispatcher::Refused, Dispatcher::Unavailable => e
      skipped << membership.organization_id
      Rails.logger.warn("Dev environment sign-in: skipped the Organization #{membership.organization.slug} " \
                        "until the next run: #{e.message}")
    rescue StandardError => e
      Rails.logger.error("Dev environment sign-in of member #{membership.id}: #{e.class}: #{e.message}")
    end
  end
end
