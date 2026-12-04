# frozen_string_literal: true

class FactoryDashboard
  NAME = "Factory"
  DEFAULT_RANGE = "30d"
  FILTER = "project"

  CHARTS = YAML.safe_load_file(Rails.root.join("config/factory_dashboard_queries.yml")).fetch("charts")
    .map { |chart| [ chart.fetch("title"), chart.fetch("query"), chart.fetch("options") ] }.freeze

  def self.make_once(organization:, user:)
    new(organization, user).make_once
  rescue StandardError => e
    Rails.logger.error("The starter Factory Dashboard was not made: #{e.class}: #{e.message}")
    nil
  end

  def initialize(organization, user)
    @organization = organization
    @user = user
  end

  def make_once
    project = @organization.agent_project
    return if project.nil? || @organization.factory_dashboard_made_at

    Dashboard.transaction do
      claimed = Organization.where(id: @organization.id, factory_dashboard_made_at: nil)
        .update_all(factory_dashboard_made_at: Time.current)
      make(project) if claimed == 1
    end
  end

  private

  def make(project)
    dashboard = @organization.dashboards.create!(
      name: NAME, default_range: DEFAULT_RANGE, created_by: @user, filters: [ project_filter(project) ],
      description: "What the factory costs, how fast it is and how often people take its PRs.",
    )
    CHARTS.each_with_index do |(title, query, options), i|
      dashboard.charts.create!(project: project, title: title, query: query, viz: "line", options: options,
                               x: (i % 2) * 6, y: (i / 2) * 4, w: 6, h: 4)
    end
    dashboard
  end

  def project_filter(project)
    { "name" => FILTER, "label" => "Project", "kind" => "select", "multiple" => true,
      "options" => { "from" => "field", "project_id" => project.id, "field" => "factory.project" } }
  end
end
