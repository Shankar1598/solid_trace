# frozen_string_literal: true

module McpTools
  # The Console pages a tool's answers link to, so a person can open what the
  # agent saw.
  class Links
    def initialize(console_url)
      @console_url = console_url.chomp("/")
    end

    def user_settings
      url(routes.user_settings_path)
    end

    # Settings → Email, the install's, shown under organization.
    def email_settings(organization)
      url(routes.email_settings_path(org_slug: organization.slug))
    end

    # The Overview over a range of Overview::RANGES, Today's without one.
    def overview(organization, range = Overview::DEFAULT_RANGE)
      url(routes.overview_path(org_slug: organization.slug, range: range == Overview::DEFAULT_RANGE ? nil : range))
    end

    # Settings → Instance, the install's, shown under organization.
    def instance_settings(organization)
      url(routes.instance_settings_path(org_slug: organization.slug))
    end

    def projects(organization)
      url(routes.projects_path(org_slug: organization.slug))
    end

    def project(project)
      url(routes.project_path(project, org_slug: project.organization.slug))
    end

    # A Project's Log transform page: its program, versions and running
    # counts.
    def log_transform(project)
      url(routes.project_log_transform_path(project, org_slug: project.organization.slug))
    end

    # The Logs explorer on a Project, with a Query or SQL and a TimeRange, as
    # lib/logs/explorerState.ts reads its URL. viz is how a table is drawn
    # (line, area, bars or table); the explorer picks when it's nil.
    def explorer(project, range:, query: nil, sql: nil, viz: nil)
      search = range.link_params.merge(mode: sql ? "sql" : "query", q: query.presence, sql: sql.presence, viz: viz).compact
      url(routes.project_logs_path(project, org_slug: project.organization.slug, **search))
    end

    # A Project's Performance page over a TimeRange, in an environment or
    # every one.
    def performance(project, range:, environment: nil)
      search = range.link_params.merge(environment: environment.presence).compact
      url(routes.project_performance_path(project, org_slug: project.organization.slug, **search))
    end

    # A Transaction's page, as performance's.
    def transaction(project, name, range:, environment: nil)
      search = range.link_params.merge(name: name, environment: environment.presence).compact
      url(routes.transaction_project_performance_path(project, org_slug: project.organization.slug, **search))
    end

    # The Runs page with its filters (project, state) and a TimeRange in
    # its query string, as the page reads its URL.
    def runs(organization, range:, project: nil, state: nil)
      search = range.link_params.merge(project: project.presence, state: state.presence).compact
      url("/#{organization.slug}/runs?#{search.to_query}")
    end

    # One Run's page.
    def run(organization, run_id)
      url("/#{organization.slug}/runs/#{ERB::Util.url_encode(run_id)}")
    end

    # The Factory memory page, with the Project filter if given.
    def factory_memory(organization, project: nil)
      search = { project: project.presence }.compact
      url("/#{organization.slug}/factory_memory#{"?#{search.to_query}" if search.any?}")
    end

    # One Factory memory file's page, opened at one version with version.
    def memory_file(organization, project, name, version: nil)
      search = { version: version }.compact
      url("/#{organization.slug}/factory_memory/#{ERB::Util.url_encode(project)}/#{ERB::Util.url_encode(name)}" \
          "#{"?#{search.to_query}" if search.any?}")
    end

    # The Agent sessions page with a TimeRange, its filters (person,
    # repository, project, run) and its order (sort, direction) in its
    # query string, as the page reads its URL.
    def agent_sessions(organization, range:, filters: {}, order: {})
      search = range.link_params.merge(filters.compact, order.compact)
      url(routes.agent_sessions_path(org_slug: organization.slug, **search))
    end

    # One Agent session's page.
    def agent_session(organization, id)
      url(routes.agent_session_path(org_slug: organization.slug, id: id))
    end

    def review_records(organization)
      url(routes.review_records_path(org_slug: organization.slug))
    end

    # One Review record's page: the newest record of the PR of key, or the
    # record with id.
    def review_record(organization, key: nil, id: nil)
      url(routes.review_record_path(org_slug: organization.slug, key: key, id: id))
    end

    def evidence_files(organization)
      url(routes.evidence_files_path(org_slug: organization.slug))
    end

    # One Evidence file's page.
    def evidence_file(organization, id)
      url(routes.evidence_file_path(org_slug: organization.slug, id: id))
    end

    # A fresh Invite link for an Invited user to organization.
    def invite(user, organization)
      user.invite_url(organization, console_url: @console_url)
    end

    # The Organization's Members page.
    def members(organization)
      url(routes.organization_users_path(org_slug: organization.slug))
    end

    def dashboards(organization)
      url(routes.dashboards_path(org_slug: organization.slug))
    end

    # A Dashboard, over its default range or the TimeRange given, with the
    # filter values given, {name => [values]}, in the page's query string.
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

    def organization_settings(organization)
      url(routes.organization_path(org_slug: organization.slug))
    end

    def integrations(organization)
      url(routes.integrations_path(org_slug: organization.slug))
    end

    # The Issues page, with the filters given: status, query, project_id,
    # range, sort and page, as IssuesController#index takes them.
    def issues(organization, **filters)
      url(routes.issues_path(org_slug: organization.slug, **filters.compact))
    end

    # An Issue's page, on its latest Event or the Event whose id is event.
    def issue(issue, event: nil)
      url(routes.project_issue_path(issue.project, issue, org_slug: issue.project.organization.slug, event_id: event.presence))
    end

    # A trace's page, at the time given for one its SDK didn't sample.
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
