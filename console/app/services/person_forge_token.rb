# frozen_string_literal: true

class PersonForgeToken
  PATH = "/api/v1/me/forge-token"

  def initialize(user:, organization:)
    @user = user
    @organization = organization
  end

  def set_at
    Dispatcher.new(user: @user, organization: @organization, limits: Dispatcher::SHORT).request(:get, PATH)["set_at"]
  end

  def set(token)
    dispatcher.request(:put, PATH, body: { token: token })
  end

  def clear
    dispatcher.request(:delete, PATH)
  end

  private

  def dispatcher
    Dispatcher.new(user: @user, organization: @organization)
  end
end
