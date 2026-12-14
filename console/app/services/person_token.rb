# frozen_string_literal: true

# A token that a person sets for their own dev environments, kept by the
# Dispatcher. Only Console's own token can set and clear it there.
class PersonToken
  KINDS = {
    "forge_token" => { path: "/api/v1/me/forge-token", name: "Personal Bitbucket token" },
    "claude_token" => { path: "/api/v1/me/claude-token", name: "Personal Claude token" },
    "sign_in_token" => { path: "/api/v1/me/sign-in-token", name: "Dev environment sign-in token" },
  }.freeze

  def initialize(kind:, user:, organization:)
    @path = KINDS.fetch(kind)[:path]
    @user = user
    @organization = organization
  end

  def set_at
    Dispatcher.new(user: @user, organization: @organization, limits: Dispatcher::SHORT).request(:get, @path)["set_at"]
  end

  def set(token)
    dispatcher.request(:put, @path, body: { token: token })
  end

  def clear
    dispatcher.request(:delete, @path)
  end

  private

  def dispatcher
    Dispatcher.new(user: @user, organization: @organization)
  end
end
