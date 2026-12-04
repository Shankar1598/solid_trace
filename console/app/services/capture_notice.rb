# frozen_string_literal: true

module CaptureNotice
  NOTHING_UPLOADS = "%{organization} has no captured repositories, so no Agent session uploads from this machine."
  UPLOADS = "Your Claude Code Agent sessions in these repositories upload in full to %{organization}, " \
            "and each member of %{organization} can read them:"
  OTHERS_DO_NOT = "Agent sessions in other repositories, or in no repository, do not upload."

  module_function

  def for(organization)
    repositories = organization.agent_project&.captured_repositories || []
    if repositories.empty?
      { lead: format(NOTHING_UPLOADS, organization: organization.name), repositories: [], closing: nil }
    else
      { lead: format(UPLOADS, organization: organization.name), repositories: repositories, closing: OTHERS_DO_NOT }
    end
  end

  def for_scopes(organization, scopes)
    self.for(organization) if scopes.any? { |scope| scope.name == "sessions:write" }
  end
end
