# frozen_string_literal: true

class DevEnvironmentSignIn
  def initialize(user:, organization:)
    @user = user
    @organization = organization
  end

  def on_since
    delivered_tokens.maximum(:created_at)
  end

  def turn_on
    issue { membership.update!(dev_environment_sign_in_off_at: nil) }
  end

  def turn_on_by_default
    issue { membership.dev_environment_sign_in_off_at.nil? }
  end

  def turn_off
    membership.update!(dev_environment_sign_in_off_at: Time.current, dev_environment_sign_in_sent_at: nil)
    tokens.destroy_all
    person_token.clear
  end

  private

  # A SQLite transaction begins IMMEDIATE, with the write lock, so no other
  # turn_on or turn_off runs between the check and the new token. The new
  # token replaces an undelivered one.
  def issue
    token, secret = ApiToken.transaction do
      next unless yield && !delivered_tokens.exists?

      tokens.destroy_all
      ApiToken.issue_sign_in!(user: @user, organization: @organization)
    end
    return unless token

    sent_at = Time.current
    url = @organization.dispatcher_url
    begin
      person_token.set(secret)
    rescue Dispatcher::Refused, Dispatcher::Unavailable => e
      token.destroy!
      clear_unless_on_after_failure if e.is_a?(Dispatcher::Unavailable) || e.server_fault?
      raise
    end
    mark_sent_or_withdraw(token, sent_at, url)
  end

  def mark_sent_or_withdraw(token, sent_at, url)
    sent = ApiToken.transaction do
      membership = self.membership
      next false unless ApiToken.exists?(token.id) && membership.dev_environment_sign_in_off_at.nil? &&
                        Organization.where(id: @organization.id).pick(:dispatcher_url) == url

      membership.update!(dev_environment_sign_in_sent_at: sent_at)
    end
    return if sent

    token.destroy
    clear_unless_on
  end

  # A newer sign-in token's own PUT replaced the Dispatcher's copy.
  def clear_unless_on
    person_token.clear unless tokens.exists?
  end

  # The Dispatcher may have stored the token before the failure.
  def clear_unless_on_after_failure
    clear_unless_on
  rescue Dispatcher::Refused, Dispatcher::Unavailable
    nil
  end

  def membership
    @user.organization_users.find_by!(organization: @organization)
  end

  def tokens
    ApiToken.sign_ins.where(user: @user, organization: @organization)
  end

  def delivered_tokens
    ApiToken.delivered_sign_ins.where(user: @user, organization: @organization)
  end

  def person_token
    PersonToken.new(kind: "sign_in_token", user: @user, organization: @organization)
  end
end
