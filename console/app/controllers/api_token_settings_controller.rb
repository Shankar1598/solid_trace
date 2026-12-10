# frozen_string_literal: true

class ApiTokenSettingsController < ApplicationController
  layout "dashboard"
  before_action :set_current_org

  BROWSER_SIGN_IN_NOTE = "Sign-in through the browser needs an HTTPS Console URL, so MCP clients use API tokens here. " \
                         "To turn it on, the operator sets CONSOLE_URL to an https:// address in deploy/.env and " \
                         "restarts Console. If Settings → Instance has an http:// Console URL, an Instance admin then " \
                         "changes it to https:// or clears it."

  def show
    render inertia: "Settings/ApiTokens", props: {
      api_tokens: current_user.api_tokens.where(parent_id: nil).includes(:organization, :project)
                              .order(created_at: :desc, id: :desc).map { |t| ApiTokenSerializer.new(t).as_json },
      scopes: Oauth::Scopes.for_people.map { |scope| { name: scope.name, text: scope.text } },
      organizations: current_user.organizations_by_name.map { |o| { id: o.id, slug: o.slug, name: o.name } },
      projects: current_user.organizations_by_name.includes(:projects).flat_map do |organization|
        organization.projects.sort_by(&:name).map { |p| { id: p.id, slug: p.slug, name: p.name, organization_id: organization.id } }
      end,
      dispatcher: {
        scopes: Oauth::Scopes::DISPATCHER,
        organizations: current_user.organizations_by_name.where(organizations_users: { role: OrganizationUser.roles[:admin] })
                                   .map { |o| { id: o.id, slug: o.slug, name: o.name } },
      },
      mcp_url: "#{console_url}/mcp",
      browser_sign_in_note: (BROWSER_SIGN_IN_NOTE unless Oauth::Issuer.current.on?),
    }
  end
end
