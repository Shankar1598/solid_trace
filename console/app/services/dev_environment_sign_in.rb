# frozen_string_literal: true

class DevEnvironmentSignIn
  def initialize(user:, organization:)
    @user = user
    @organization = organization
  end

  def on_since
    tokens.map(&:created_at).max
  end

  def turn_on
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
