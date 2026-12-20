# frozen_string_literal: true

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
