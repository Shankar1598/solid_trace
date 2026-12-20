# frozen_string_literal: true

# The "More settings" box at the end of an admin page: the settings of the
# registry that the page has no form for, read-only, and a prompt that an
# admin gives to their Claude. The box reads the registry and keeps no list of
# settings, so a new registry key shows with no change here.
module MoreSettings
  PAGES = {
    agent_sessions: {
      scope: "agent_sessions",
      except: [ "agent_sessions.captured_repositories" ],
      prompt: "Use solidtrace to set Artifact Retention to 30 days",
    },
  }.freeze

  module_function

  def for(page, user:, organization:)
    return unless organization.admin?(user)

    box = PAGES.fetch(page)
    rows = SettingsRegistry.new(user: user, organization: organization).list(scope: box[:scope])
    { rows: rows.reject { |row| box[:except].include?(row[:key]) }, prompt: box[:prompt] }
  end
end
