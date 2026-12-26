# frozen_string_literal: true

class FactorySettings
  FIELDS = %w[repository folder base_branch].freeze
  SCHEDULE_FIELDS = %w[id name cron time_zone base_branch paused next_at].freeze
  ID = /\A[A-Za-z0-9_-]{1,64}\z/

  class NoSettings < StandardError
    def initialize(message = "Save the Factory settings before you add a route.")
      super
    end
  end

  class OlderDispatcher < StandardError
    def initialize(message = "The Dispatcher is older than the PR gate, so it cannot set the mode. Upgrade the Dispatcher first.")
      super
    end
  end

  def initialize(user:, project:, limits: {})
    @project = project
    @dispatcher = Dispatcher.new(user: user, organization: project.organization, limits: limits)
  end

  def section(admin: false)
    found = current
    # An older Dispatcher gives no pr_gate and refuses one, so the page has none then.
    settings = found&.slice(*FIELDS, "task_list", "pr_gate")
    section = { settings: settings, routes: routes_of(found), schedules: schedules }
    section[:tracker_connections] = tracker_connections if admin
    section
  rescue Dispatcher::Unavailable, Dispatcher::Refused => e
    { error: FactorySettings.message(e) }
  end

  def save(values)
    found = current
    body = FIELDS.index_with { |name| values[name].to_s.strip }
    body["connection"] = found&.fetch("connection", "").to_s
    body["task_list"] = ActiveModel::Type::Boolean.new.cast(values["task_list"]) == true if values.key?("task_list")
    body["pr_gate"] = values["pr_gate"].to_s if values.key?("pr_gate")
    put(body)
  end

  def pr_gate
    current&.fetch("pr_gate", nil)
  rescue Dispatcher::Unavailable, Dispatcher::Refused
    nil
  end

  def save_pr_gate(mode)
    found = current
    unless found
      raise NoSettings, "This Project has no Factory settings, so it has no PR gate. An Organization admin saves " \
                        "them in the Factory section of the Project's page first."
    end
    # An older Dispatcher refuses pr_gate with an error that does not say why.
    raise OlderDispatcher unless found.key?("pr_gate")

    put(saved_values(found).merge("pr_gate" => mode))
  end

  def add_route(connection, match)
    route = { "connection" => connection.to_s.strip, "match" => match.to_s.strip }
    change_routes { |routes| routes + [ route ] }
  end

  def remove_route(connection, match)
    route = { "connection" => connection.to_s, "match" => match.to_s }
    change_routes { |routes| routes - [ route ] }
  end

  def change_schedule(id, action)
    @dispatcher.request(:post, "/api/v1/schedules/#{ERB::Util.url_encode(id)}/#{action}")
  end

  def self.message(error)
    error.message.upcase_first
  end

  private

  def put(body)
    @dispatcher.request(:put, "/api/v1/projects/#{ERB::Util.url_encode(@project.slug)}/settings", body: body)
  end

  def change_routes
    found = current
    raise NoSettings unless found

    body = saved_values(found)
    body["routes"] = yield(routes_of(found))
    put(body)
  end

  # The values that each save replaces. A save keeps the others when it does not send them.
  def saved_values(found)
    (FIELDS + [ "connection" ]).index_with { |name| found[name].to_s }
  end

  def current
    list = @dispatcher.request(:get, "/api/v1/projects")
    projects = list_in(list, "projects")
    projects.find do |settings|
      settings.is_a?(Hash) && settings["project"] == @project.slug && !settings["orphaned"]
    end
  end

  def routes_of(settings)
    list_in(settings, "routes").filter_map do |route|
      { "connection" => route["connection"].to_s, "match" => route["match"].to_s } if route.is_a?(Hash)
    end
  end

  def schedules
    answer = @dispatcher.request(:get, "/api/v1/schedules?project=#{ERB::Util.url_encode(@project.slug)}")
    list_in(answer, "schedules").filter_map do |schedule|
      next unless schedule.is_a?(Hash) && schedule["id"].to_s.match?(ID)

      id = schedule["id"].to_s
      schedule.slice(*SCHEDULE_FIELDS).merge(
        "last_run" => last_run(schedule["last_run"]),
        "pause_path" => paths.pause_project_factory_schedule_path(@project, id, org_slug: org_slug),
        "continue_path" => paths.continue_project_factory_schedule_path(@project, id, org_slug: org_slug),
      )
    end
  end

  def last_run(run)
    return nil unless run.is_a?(Hash) && run["id"].to_s.match?(ID)

    run.slice("id", "state", "fired_at").merge("path" => paths.run_path(run["id"].to_s, org_slug: org_slug))
  end

  def paths
    Rails.application.routes.url_helpers
  end

  def org_slug
    @project.organization.slug
  end

  def tracker_connections
    list_in(@dispatcher.request(:get, "/api/v1/connections"), "connections").filter_map do |connection|
      connection["name"].to_s if connection.is_a?(Hash) && connection["tracker"].is_a?(Hash)
    end
  end

  def list_in(answer, key)
    answer.is_a?(Hash) && answer[key].is_a?(Array) ? answer[key] : []
  end
end
