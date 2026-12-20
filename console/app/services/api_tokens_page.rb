# frozen_string_literal: true

# The API tokens & MCP content: this person's API tokens, the scopes and
# limits that a new token can have, and how an MCP client signs in.
module ApiTokensPage
  BROWSER_SIGN_IN_NOTE = "Sign-in through the browser needs an HTTPS Console URL, so MCP clients use API tokens here. " \
                         "To turn it on, the operator sets CONSOLE_URL to an https:// address in deploy/.env and " \
                         "restarts Console. If Settings → Instance has an http:// Console URL, an Instance admin then " \
                         "changes it to https:// or clears it."

  module_function

  def props(user:, console_url:)
    organizations = user.organizations_by_name
    {
      api_tokens: user.api_tokens.where(parent_id: nil).includes(:organization, :project)
                      .order(created_at: :desc, id: :desc).map { |t| ApiTokenSerializer.new(t).as_json },
      scopes: Oauth::Scopes.for_people.map { |scope| { name: scope.name, text: scope.text } },
      organizations: organizations.map { |o| { id: o.id, slug: o.slug, name: o.name } },
      projects: organizations.includes(:projects).flat_map do |organization|
        organization.projects.sort_by(&:name).map { |p| { id: p.id, slug: p.slug, name: p.name, organization_id: organization.id } }
      end,
      dispatcher: {
        scopes: Oauth::Scopes::DISPATCHER,
        organizations: organizations.where(organizations_users: { role: OrganizationUser.roles[:admin] })
                                    .map { |o| { id: o.id, slug: o.slug, name: o.name } },
      },
      mcp_url: "#{console_url}/mcp",
      browser_sign_in_note: (BROWSER_SIGN_IN_NOTE unless Oauth::Issuer.current.on?),
    }
  end
end
