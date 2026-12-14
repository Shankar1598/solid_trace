# frozen_string_literal: true

# The switch "Sign in my Dev environments" of one member of an Organization
# with a Dispatcher. It is on by default: DevEnvironmentSignInDefaultJob
# calls turn_on_by_default for each member who has no sign-in token and did
# not turn it off. turn_off keeps the off choice; only turn_on clears it.
class DevEnvironmentSignIn
  def initialize(user:, organization:)
    @user = user
    @organization = organization
  end

  def on_since
    tokens.maximum(:created_at)
  end

  def turn_on
    issue { membership.update!(dev_environment_sign_in_off_at: nil) }
  end

  def turn_on_by_default
    issue { membership.dev_environment_sign_in_off_at.nil? }
  end

  def turn_off
    membership.update!(dev_environment_sign_in_off_at: Time.current)
    tokens.destroy_all
    person_token.clear
  end

  private

  # A SQLite transaction begins IMMEDIATE, with the write lock, so no other
  # turn_on or turn_off runs between the check and the new token. The
  # Dispatcher call is outside it, so the person can turn it off or revoke
  # the token during the call: then clear the copy that the call sent.
  def issue
    token, secret = ApiToken.transaction do
      ApiToken.issue_sign_in!(user: @user, organization: @organization) if yield && !tokens.exists?
    end
    return unless token

    begin
      person_token.set(secret)
    rescue Dispatcher::Refused, Dispatcher::Unavailable
      token.destroy!
      raise
    end
    return if ApiToken.exists?(token.id) && membership.dev_environment_sign_in_off_at.nil?

    token.destroy
    person_token.clear
  end

  def membership
    @user.organization_users.find_by!(organization: @organization)
  end

  def tokens
    ApiToken.sign_ins.where(user: @user, organization: @organization)
  end

  def person_token
    PersonToken.new(kind: "sign_in_token", user: @user, organization: @organization)
  end
end
