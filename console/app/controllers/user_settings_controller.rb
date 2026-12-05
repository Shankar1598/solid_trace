# frozen_string_literal: true

class UserSettingsController < ApplicationController
  include UsesPasskeys
  include ReturnsToOrganization

  layout "dashboard"
  before_action :set_current_org, if: -> { params[:org_slug] }

  def show
    render inertia: "Settings/User", props: {
      user: UserSerializer.new(current_user).as_json,
      # Two-factor: the Authenticator app once set up, never its secret.
      authenticator_app: (current_user.authenticator_app? ? { set_up_at: current_user.authenticator_confirmed_at.iso8601 } : nil),
      recovery_codes_left: (current_user.recovery_codes_left if current_user.two_factor?),
      # Where Passkeys are offered and whether here, and the user's Passkeys:
      # those made for another host (other_host) can't be used, only removed,
      # and still count as Two-factor (ADR 0018).
      passkey_offer: passkey_offer_prop,
      passkeys: current_user.passkeys.order(:created_at).map { |passkey|
        { id: passkey.id, name: passkey.name, host: passkey.host, other_host: passkey.host != passkey_offer.host,
          created_at: passkey.created_at.iso8601, last_used_at: passkey.last_used_at&.iso8601 }
      },
      # The live Grants that have had a token, newest first, each with Revoke
      # (SignedInClientsController).
      signed_in_clients: current_user.oauth_grants.signed_in_clients.map { |grant| signed_in_client(grant) },
      # From the set-up page (?org=): where adding a first Passkey returns.
      return_organization: return_organization&.then { |organization| { name: organization.name, slug: organization.slug } },
      # The user's Personal Bitbucket token for dev environments: only when it
      # was set, never the token. Only on the Organization's page, with a
      # Dispatcher URL.
      forge_token: forge_token_prop,
    }
  end

  def update
    if current_user.update(user_params)
      redirect_back_or_to settings_page, notice: "User settings updated"
    else
      redirect_back_or_to settings_page, inertia: { errors: current_user.errors.to_hash }
    end
  end

  private

  def signed_in_client(grant)
    client = grant.client
    {
      id: grant.id,
      client: { name: client.name, name_checked: client.name_checked?, host: client.host, first_party: client.first_party? },
      organization: { name: grant.organization.name, slug: grant.organization.slug },
      approved_via: grant.approved_via,
      user_agent: grant.user_agent,
      approved_at: grant.approved_at.iso8601,
      last_used_at: grant.last_used_at&.iso8601,
    }
  end

  # { set_at, path, error }: when the user set their Personal Bitbucket token (nil:
  # not set), where the form sends it, and why the Dispatcher did not say.
  def forge_token_prop
    return nil unless @current_org && Dispatcher.on?

    path = user_forge_token_path(org_slug: @current_org.slug)
    { set_at: PersonForgeToken.new(user: current_user, organization: @current_org).set_at, path: path, error: nil }
  rescue Dispatcher::Refused, Dispatcher::Unavailable => e
    { set_at: nil, path: path, error: FactorySettings.message(e) }
  end

  def user_params
    params.require(:user).permit(:name)
  end

  # The page is served with and without an Organization.
  def settings_page
    @current_org ? user_path(org_slug: @current_org.slug) : user_settings_path
  end
end
