# frozen_string_literal: true

module McpTools
  class ListMembers < Base
    description "Lists an Organization's members by name: each one's name, email and role (admin or member). " \
                "For an admin, also each member's live SolidTrace CLI sign-ins, with the CLI version (null " \
                "until the CLI calls Console) and the last use. update_issue assigns Issues by these emails."
    read_only!
    takes_organization

    def run
      memberships = organization.organization_users.includes(:user).order("users.name").references(:user)
      cli_sign_ins = cli_sign_ins_by_user if memberships.any? { |membership| membership.user == user && membership.admin? }

      json({ organization: organization.slug,
             members: memberships.map { |membership| member_json(membership, cli_sign_ins) } },
        link: links.members(organization))
    end

    private

    def member_json(membership, cli_sign_ins)
      member = { name: membership.user.name, email: membership.user.email, role: membership.role }
      member[:cli_sign_ins] = cli_sign_ins.fetch(membership.user_id, []) if cli_sign_ins
      member
    end

    def cli_sign_ins_by_user
      Oauth::Grant.where(organization: organization).joins(:client).where(oauth_clients: { kind: "first_party" })
        .signed_in_clients
        .group_by(&:user_id)
        .transform_values do |grants|
          grants.map { |grant| { version: grant.client_version, last_used_at: grant.last_used_at&.iso8601 } }
        end
    end
  end
end
