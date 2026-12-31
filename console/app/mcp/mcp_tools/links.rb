# frozen_string_literal: true

module McpTools
  class Links
    def initialize(console_url)
      @console_url = console_url.chomp("/")
    end

    def user_settings
      url(routes.user_settings_path)
    end

    def email_settings(organization)
      url(routes.email_settings_path(org_slug: organization.slug))
    end

    def overview(organization, range = Overview::DEFAULT_RANGE)
      url(routes.overview_path(org_slug: organization.slug, range: range == Overview::DEFAULT_RANGE ? nil : range))
    end

    def instance_settings(organization)
      url(routes.instance_settings_path(org_slug: organization.slug))
    end

    def projects(organization)
      url(routes.projects_path(org_slug: organization.slug))
    end

    def project(project)
      url(routes.project_path(project, org_slug: project.organization.slug))
    end

    def log_transform(project)
      url(routes.project_log_transform_path(project, org_slug: project.organization.slug))
    end

    def explorer(project, range:, query: nil, sql: nil, viz: nil)
      search = range.link_params.merge(mode: sql ? "sql" : "query", q: query.presence, sql: sql.presence, viz: viz).compact
      url(routes.project_logs_path(project, org_slug: project.organization.slug, **search))
    end

    def performance(project, range:, environment: nil)
      search = range.link_params.merge(environment: environment.presence).compact
      url(routes.project_performance_path(project, org_slug: project.organization.slug, **search))
    end

    def transaction(project, name, range:, environment: nil)
      search = range.link_params.merge(name: name, environment: environment.presence).compact
      url(routes.transaction_project_performance_path(project, org_slug: project.organization.slug, **search))
    end

    def test_runs(project)
      url(routes.project_test_runs_path(project, org_slug: project.organization.slug))
    end

    def test_run(project, run_id, at:)
      url(routes.project_test_run_path(project, run_id, org_slug: project.organization.slug, at: at))
    end

    def runs(organization, range:, project: nil, state: nil)
      search = range.link_params.merge(project: project.presence, state: state.presence, view: "list").compact
      url("/#{organization.slug}/runs?#{search.to_query}")
    end

    def run(organization, run_id)
      url("/#{organization.slug}/runs/#{ERB::Util.url_encode(run_id)}")
    end

    def machines(organization)
      url("/#{organization.slug}/machines")
    end

    def factory_memory(organization, project: nil)
      search = { project: project.presence }.compact
      url("/#{organization.slug}/factory_memory#{"?#{search.to_query}" if search.any?}")
    end

    def memory_file(organization, project, name, version: nil)
      search = { version: version }.compact
      url("/#{organization.slug}/factory_memory/#{ERB::Util.url_encode(project)}/#{ERB::Util.url_encode(name)}" \
          "#{"?#{search.to_query}" if search.any?}")
    end

    def agent_sessions(organization, range:, filters: {}, order: {})
      search = range.link_params.merge(filters.compact, order.compact)
      url(routes.agent_sessions_path(org_slug: organization.slug, **search))
    end

    def agent_session(organization, id)
      url(routes.agent_session_path(org_slug: organization.slug, id: id))
    end

    def review_records(organization)
      url(routes.review_records_path(org_slug: organization.slug))
    end

    def review_record(organization, key: nil, id: nil)
      url(routes.review_record_path(org_slug: organization.slug, key: key, id: id))
    end

    def artifacts(organization)
      url(routes.artifacts_path(org_slug: organization.slug))
    end

    def artifact(organization, id)
      url(routes.artifact_path(org_slug: organization.slug, id: id))
    end

    def invite(user, organization)
      user.invite_url(organization, console_url: @console_url)
    end

    def members(organization)
      url(routes.organization_users_path(org_slug: organization.slug))
    end

    def dashboards(organization)
      url(routes.dashboards_path(org_slug: organization.slug))
    end

    def dashboard(dashboard, range: nil, values: {})
      search = (range ? range.link_params : {}).merge(Dashboard.filter_link_params(values))
      path = routes.dashboard_path(dashboard, org_slug: dashboard.organization.slug)
      url(search.empty? ? path : "#{path}?#{Rack::Utils.build_query(search)}")
    end

    def monitor(monitor)
      url(routes.monitor_path(monitor, org_slug: monitor.organization.slug))
    end

    def monitors(organization)
      url(routes.monitors_path(org_slug: organization.slug))
    end

    def agent_session_settings(organization)
      url(routes.agent_session_settings_path(org_slug: organization.slug))
    end

    def capture_setup(organization)
      url(routes.capture_setup_path(org_slug: organization.slug))
    end

    def organization_settings(organization)
      url(routes.organization_path(org_slug: organization.slug))
    end

    def integrations(organization)
      url(routes.integrations_path(org_slug: organization.slug))
    end

    def issues(organization, **filters)
      url(routes.issues_path(org_slug: organization.slug, **filters.compact))
    end

    def issue(issue, event: nil)
      url(routes.project_issue_path(issue.project, issue, org_slug: issue.project.organization.slug, event_id: event.presence))
    end

    def trace(organization, trace_id, time: nil)
      url(routes.trace_path(org_slug: organization.slug, trace_id: trace_id, time: time&.utc&.iso8601))
    end

    private

    def routes
      Rails.application.routes.url_helpers
    end

    def url(path)
      "#{@console_url}#{path}"
    end
  end
end
