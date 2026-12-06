# frozen_string_literal: true

# Console's calls to the Dispatcher for the signed-in user's Personal
# Bitbucket token (cli/dispatcherapi PersonForgeTokenPath). A dev environment clones,
# saves and commits with the token of the person who started it, as that
# person. Each call goes as the user, with Console's factory token, so the
# Dispatcher sets, reads and clears the token of that user only. An answer
# is { "set_at" => time or nil }: never the token. Each call raises what
# Dispatcher raises (Dispatcher::Refused, Dispatcher::Unavailable).
#
# No MCP tool sets the token: a token must not set another token.
class PersonForgeToken
  PATH = "/api/v1/me/forge-token"

  def initialize(user:, organization:)
    @user = user
    @organization = organization
  end

  # When the user set their token, or nil. The call has the short limits:
  # the Settings page shows also when the Dispatcher does not answer.
  def set_at
    Dispatcher.new(user: @user, organization: @organization, limits: Dispatcher::SHORT).request(:get, PATH)["set_at"]
  end

  # Sets or replaces the token. The commits of a dev environment have the
  # user's name and email as introspection gives them at its start.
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
