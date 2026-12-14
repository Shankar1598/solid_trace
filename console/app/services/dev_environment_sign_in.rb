# frozen_string_literal: true

# The switch "Sign in my Dev environments" of a person in an Organization.
# On, the person has a Dev environment sign-in token, and the Dispatcher
# keeps a sealed copy of it. The Dispatcher makes a child token of it for
# each Dev environment of the person, so the CLI and the MCP server in that
# Dev environment act as the person.
class DevEnvironmentSignIn
  def initialize(user:, organization:)
    @user = user
    @organization = organization
  end

  def on_since
    tokens.map(&:created_at).max
  end

  # A second turn_on does nothing: a new token would revoke the child
  # tokens of the Dev environments that run. A token that the Dispatcher
  # does not take is revoked at once.
  def turn_on
    return if on_since

    token, secret = ApiToken.issue!(user: @user, organization_id: @organization.id, name: ApiToken::SIGN_IN_NAME,
                                    scopes: Oauth::Scopes::SIGN_IN, made_by_sign_in_switch: true)
    begin
      person_token.set(secret)
    rescue Dispatcher::Refused, Dispatcher::Unavailable
      token.destroy!
      raise
    end
  end

  # The revoke comes first, with each child token: when the Dispatcher does
  # not answer, its copy no longer works.
  def turn_off
    tokens.each(&:destroy!)
    person_token.clear
  end

  private

  def tokens
    ApiToken.sign_ins_of(@user, @organization)
  end

  def person_token
    PersonToken.new(kind: "sign_in_token", user: @user, organization: @organization)
  end
end
