# frozen_string_literal: true

class UserSettingsController < ApplicationController
  include UsesPasskeys
  include ReturnsToOrganization

  layout "dashboard"
  before_action :set_current_org, if: -> { params[:org_slug] }

  def show
    render inertia: "Settings/User", props: {
      user: UserSerializer.new(current_user).as_json,
      authenticator_app: (current_user.authenticator_app? ? { set_up_at: current_user.authenticator_confirmed_at.iso8601 } : nil),
      recovery_codes_left: (current_user.recovery_codes_left if current_user.two_factor?),
      passkey_offer: passkey_offer_prop,
      passkeys: current_user.passkeys.order(:created_at).map { |passkey|
        { id: passkey.id, name: passkey.name, host: passkey.host, other_host: passkey.host != passkey_offer.host,
          created_at: passkey.created_at.iso8601, last_used_at: passkey.last_used_at&.iso8601 }
      },
      signed_in_clients: current_user.oauth_grants.signed_in_clients.map { |grant| signed_in_client(grant) },
      return_organization: return_organization&.then { |organization| { name: organization.name, slug: organization.slug } },
      forge_token: person_token_prop("forge_token"),
      claude_token: person_token_prop("claude_token"),
      dev_environment_sign_in: dev_environment_sign_in_prop,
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

  def person_token_prop(kind)
    return nil unless Dispatcher.on?(@current_org)

    path = public_send(:"user_#{kind}_path", org_slug: @current_org.slug)
    raise @dispatcher_unavailable if @dispatcher_unavailable

    { set_at: PersonToken.new(kind: kind, user: current_user, organization: @current_org).set_at, path: path, error: nil }
  rescue Dispatcher::Refused, Dispatcher::Unavailable => e
    # A Dispatcher that did not answer the first token's call would make the page wait as long again for the next.
    @dispatcher_unavailable = e if e.is_a?(Dispatcher::Unavailable)
    { set_at: nil, path: path, error: FactorySettings.message(e) }
  end

  def dev_environment_sign_in_prop
    return nil unless Dispatcher.on?(@current_org)

    on_since = DevEnvironmentSignIn.new(user: current_user, organization: @current_org).on_since
    { on_since: on_since&.iso8601, path: dev_environment_sign_in_path(org_slug: @current_org.slug) }
  end

  def user_params
    params.require(:user).permit(:name)
  end

  def settings_page
    @current_org ? user_path(org_slug: @current_org.slug) : user_settings_path
  end
end
