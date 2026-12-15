# frozen_string_literal: true

module McpTools
  class Base < MCP::Tool
    ORGANIZATION = {
      type: "string",
      description: "The Organization's slug. Leave it out when you belong to one Organization; whoami lists yours.",
    }.freeze
    PROJECT = { type: "string", description: "The Project's slug, in the Organization. list_projects lists them." }.freeze
    RANGE = {
      type: "string",
      description: "How far back from now to read: a whole number of m, h or d, such as 15m, 1h, 24h or 7d. " \
                   "1h when neither range nor from and to is given.",
    }.freeze
    FROM = { type: "string", description: "Where to start reading, as an ISO 8601 time. Give it with to, instead of range." }.freeze
    TO = { type: "string", description: "Where to stop reading, as an ISO 8601 time. Give it with from, instead of range." }.freeze
    READING_LESS = "To read less, filter with == or in on service and file, which every Project's Logs are sorted by: " \
                   "query_language_reference's Reading less says how.".freeze

    LISTED_BY = {
      "Organization" => [ "Organization", "whoami" ],
      "Project" => [ "Project", "list_projects" ],
      "Dashboard" => [ "Dashboard", "list_dashboards" ],
      "DashboardChart" => [ "Chart", "get_dashboard" ],
      "DashboardSection" => [ "Section", "get_dashboard" ],
      "LogMonitor" => [ "Monitor", "list_monitors" ],
      "Integration" => [ "Integration", "list_integrations" ],
      "Issue" => [ "Issue", "list_issues" ],
      "Event" => [ "Event", "get_issue" ],
      "ProjectKey" => [ "key", "get_project_setup" ],
      "OrganizationUser" => [ "member", "list_members" ],
      "LogTransformVersion" => [ "Log transform version", "get_log_transform" ],
      "Artifact" => [ "Artifact", "list_artifacts" ],
    }.freeze

    class << self
      def call(server_context:, **arguments)
        user = server_context[:user]
        CallTimings.mcp_tool(name_value, arguments, user) do
          new(user: user, request_url: server_context[:request_url], arguments: arguments,
              signed_in_organization: server_context[:organization], limited_project: server_context[:project],
              instance_reach: server_context[:instance_reach]).answer
        end
      end

      def read_only!
        annotations(read_only_hint: true, destructive_hint: false, idempotent_hint: true, open_world_hint: false)
      end

      def read_only?
        annotations_value&.read_only_hint == true
      end

      def writes!(open_world: false)
        annotations(read_only_hint: false, destructive_hint: false, idempotent_hint: false, open_world_hint: open_world)
      end

      def destructive!(open_world: false)
        annotations(read_only_hint: false, destructive_hint: true, idempotent_hint: false, open_world_hint: open_world)
      end

      def argument(name, schema, required: false)
        @properties = properties.merge(name.to_sym => schema)
        @required = (required_arguments + (required ? [ name.to_sym ] : [])).uniq
        @input_schema_without_sql = nil
        input_schema({ properties: @properties, required: @required.presence }.compact)
      end

      def takes_organization
        argument :organization, ORGANIZATION
      end

      def takes_project
        takes_organization
        argument :project, PROJECT, required: true
      end

      def takes_range
        argument :range, RANGE
        argument :from, FROM
        argument :to, TO
      end

      def needs_sql_queries!
        @needs_sql_queries = true
      end

      def needs_sql_queries?
        @needs_sql_queries || false
      end

      def needs_factory!
        @needs_factory = true
      end

      def needs_factory?
        @needs_factory || false
      end

      def sql_argument(name, schema, note: nil)
        @description_without_sql ||= @description_value
        description([ @description_value, note ].compact.join(" "))
        argument(name, schema)
        @sql_arguments = sql_arguments + [ name.to_sym ]
      end

      def sql_arguments
        @sql_arguments || []
      end

      def description_value
        sql_hidden? ? @description_without_sql : super
      end

      def input_schema_value
        return super unless sql_hidden?

        @input_schema_without_sql ||= MCP::Tool::InputSchema.new(
          { properties: properties.except(*sql_arguments), required: (required_arguments - sql_arguments).presence }.compact
        )
      end

      def instance_admin_only!
        @instance_admin_only = true
      end

      def instance_admin_only?
        @instance_admin_only || false
      end

      def reads_one_project!
        @reads_one_project = true
      end

      def reads_one_project?
        @reads_one_project || false
      end

      def listed?(factory_on:)
        (!needs_sql_queries? || InstanceSetting.current.sql_queries_enabled?) &&
          (!needs_factory? || factory_on)
      end

      private

      def properties
        @properties || {}
      end

      def required_arguments
        @required || []
      end

      def sql_hidden?
        sql_arguments.any? && !InstanceSetting.current.sql_queries_enabled?
      end
    end

    attr_reader :user, :request_url, :arguments, :signed_in_organization, :limited_project

    def initialize(user:, request_url:, arguments: {}, signed_in_organization: nil, limited_project: nil,
      instance_reach: false)
      @instance_reach = instance_reach
      @user = user
      @request_url = request_url
      @arguments = arguments
      @signed_in_organization = signed_in_organization
      @limited_project = limited_project
    end

    def console_url
      @console_url ||= PublicUrls.console_url(request_url)
    end

    def answer
      run
    rescue ToolError => e
      error(e.message)
    rescue ActiveRecord::RecordNotFound => e
      error(not_found(e))
    rescue ActiveRecord::RecordInvalid => e
      error("Not saved: #{e.record.errors.full_messages.join('; ')}.")
    rescue Pundit::NotAuthorizedError
      error("Only an Organization admin can do this.")
    rescue EventStore::Rejected => e
      error(EventStore.mistakes(e.body).join("\n"))
    rescue EventStore::SQLQueriesOff => e
      error(e.message)
    rescue ChartRuns::Busy
      error("Console is busy running other Queries and charts. Run this again in a moment.")
    rescue ChartRuns::NotATable => e
      error(e.message)
    rescue EventStore::TimedOut => e
      error(timed_out(e))
    rescue EventStore::Unavailable => e
      Rails.logger.error(e.message)
      error("EventStore is unavailable. Try again shortly.")
    end

    def run
      raise NotImplementedError, "#{self.class} must define run"
    end

    private

    def organization
      @organization ||= begin
        slug = arguments[:organization].presence
        if signed_in_organization && slug && slug != signed_in_organization.slug
          raise ToolError, "This sign-in is for #{signed_in_organization.slug}. Sign in again to use another Organization."
        end

        organizations = signed_in_organization ? [ signed_in_organization ] : user.organizations.order(:slug).to_a
        slugs = organizations.map(&:slug).join(", ")

        found = if slug
          organizations.find { |org| org.slug == slug } ||
            raise(ToolError, "No Organization #{slug} among yours: #{slugs.presence || 'you belong to none'}.")
        elsif organizations.one?
          organizations.sole
        else
          raise ToolError, organizations.empty? ? "You don't belong to an Organization." : "Give organization, one of: #{slugs}."
        end

        if found.require_two_factor && !user.two_factor?
          raise ToolError, "#{found.name} requires Two-factor. Set it up in Console on Settings → User, then try again."
        end

        found
      end
    end

    def project
      @project ||= begin
        found = organization.projects.find_by(slug: arguments[:project].to_s)
        if limited_project && found != limited_project
          raise ToolError, "This token reads only the Project #{limited_project.slug} in #{limited_project.organization.slug}."
        end

        found || raise(ToolError, "No Project #{arguments[:project]} in #{organization.slug}. list_projects lists them.")
      end
    end

    SOURCE = /\A\s*\[\s*'(?:[^'\\]|\\.)*'\s*\]/

    def with_source(query, slug)
      query.sub(SOURCE) { ChartRuns.bracketed(slug) }
    end

    def time_range
      @time_range ||= TimeRange.parse(range: arguments[:range], from: arguments[:from], to: arguments[:to])
    end

    def authorize!(record, query, doing)
      Pundit.authorize(user, record, query)
    rescue Pundit::NotAuthorizedError
      raise ToolError, "Only an Organization admin can #{doing}."
    end

    def require_instance_admin!(doing)
      raise ToolError, "Only an instance admin can #{doing}." unless user.instance_admin?
    end

    def instance_page_link(page)
      organization = user.organizations_by_name.first
      links.public_send(page, organization) if organization
    end

    def policy(record)
      Pundit.policy!(user, record)
    end

    def links
      @links ||= Links.new(console_url)
    end

    def json(value, link: nil)
      text(JSON.generate(value), link: link)
    end

    def text(body, link: nil)
      MCP::Tool::Response.new([ { type: "text", text: link ? "#{body}\nConsole: #{link}" : body } ])
    end

    def error(message)
      MCP::Tool::Response.new([ { type: "text", text: message } ], error: true)
    end

    def not_found(error)
      noun, lister = LISTED_BY[error.model.to_s]
      noun ? "No such #{noun}. #{lister} lists them." : "Not found."
    end

    def timed_out(error)
      return "The run was stopped at its timeout. Try a shorter range or a narrower Query." unless error.body.is_a?(Hash)

      "#{EventStore.error_text(error.body).upcase_first}."
    end
  end
end
