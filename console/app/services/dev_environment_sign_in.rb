# frozen_string_literal: true

# The switch "Sign in my Dev environments" of one member of an Organization
# with a Dispatcher. It is on by default: DevEnvironmentSignInDefaultJob
# turns it on for each member who has no sign-in token and did not turn it
# off. turn_off keeps the off choice; turn_on clears it.
class DevEnvironmentSignIn
  def self.missing
    OrganizationUser.kept.where(dev_environment_sign_in_off_at: nil)
      .joins(:organization).where.not(organizations: { dispatcher_url: [ nil, "" ] })
      .where.not(ApiToken.sign_ins.where("api_tokens.user_id = organizations_users.user_id")
                   .where("api_tokens.organization_id = organizations_users.organization_id").arel.exists)
  end

  def initialize(user:, organization:)
    @user = user
    @organization = organization
  end

  def on_since
    tokens.maximum(:created_at)
  end

  def turn_on
    membership.update!(dev_environment_sign_in_off_at: nil)
    return if on_since

    token, secret = ApiToken.issue_sign_in!(user: @user, organization: @organization)
    begin
      person_token.set(secret)
    rescue Dispatcher::Refused, Dispatcher::Unavailable
      token.destroy!
      raise
    end
  end

  def turn_off
    membership.update!(dev_environment_sign_in_off_at: Time.current)
    tokens.destroy_all
    person_token.clear
  end

  private

  def membership
    @user.organization_users.kept.find_by!(organization: @organization)
  end

  def tokens
    ApiToken.sign_ins.where(user: @user, organization: @organization)
  end

  def person_token
    PersonToken.new(kind: "sign_in_token", user: @user, organization: @organization)
  end
end
