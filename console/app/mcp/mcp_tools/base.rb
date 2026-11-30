# frozen_string_literal: true

module McpTools
  # What every MCP server tool is built on. A tool is a subclass, named for
  # the tool (ListProjects is list_projects), that says what it does and
  # takes, and answers in #run as the user whose API token was sent:
  #
  #   class ListProjects < Base
  #     description "Lists an Organization's Projects."
  #     read_only!
  #     takes_organization
  #
  #     def run
  #       json({ projects: ... }, link: links.projects(organization))
  #     end
  #   end
  #
  # #run answers with #json or #text, ending with a Console link, or raises
  # ToolError saying what to do instead. Base answers the failures tools meet
  # (a record not found, a policy's refusal, EventStore's refusals, a busy
  # Console, a Logs answer to chart, a timeout) as tool errors the model can
  # act on.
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
    # How to write a Query that reads less, for the tools that run or save one.
    READING_LESS = "To read less, filter with == or in on service and file, which every Project's Logs are sorted by: " \
                   "query_language_reference's Reading less says how.".freeze

    # A record's name and the tool that lists its kind, for when one isn't
    # found.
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
      "EvidenceFile" => [ "Evidence file", "list_evidence_files" ],
    }.freeze

    class << self
      # The server calls a tool's class with its arguments, timed
      # (CallTimings).
      def call(server_context:, **arguments)
        user = server_context[:user]
        CallTimings.mcp_tool(name_value, arguments, user) do
          new(user: user, request_url: server_context[:request_url], arguments: arguments,
              signed_in_organization: server_context[:organization], limited_project: server_context[:project]).answer
        end
      end

      # A tool that only reads.
      def read_only!
        annotations(read_only_hint: true, destructive_hint: false, idempotent_hint: true, open_world_hint: false)
      end

      # Whether the tool only reads: an mcp:read token gets only these. A
      # tool that says nothing is not one.
      def read_only?
        annotations_value&.read_only_hint == true
      end

      # A tool that makes or changes things without destroying any.
      # open_world says it also reaches outside SolidTrace, as a Monitor's
      # run tells its Integrations.
      def writes!(open_world: false)
        annotations(read_only_hint: false, destructive_hint: false, idempotent_hint: false, open_world_hint: open_world)
      end

      # A tool that deletes or replaces things, such as a key it rotates.
      def destructive!(open_world: false)
        annotations(read_only_hint: false, destructive_hint: true, idempotent_hint: false, open_world_hint: open_world)
      end

      # Adds an argument, as a JSON Schema, to the tool's input schema. The
      # tool reads it as arguments[name].
      def argument(name, schema, required: false)
        @properties = properties.merge(name.to_sym => schema)
        @required = (required_arguments + (required ? [ name.to_sym ] : [])).uniq
        @input_schema_without_sql = nil
        input_schema({ properties: @properties, required: @required.presence }.compact)
      end

      # The organization argument, which #organization reads.
      def takes_organization
        argument :organization, ORGANIZATION
      end

      # The organization and project arguments, which #project reads.
      def takes_project
        takes_organization
        argument :project, PROJECT, required: true
      end

      # The range, from and to arguments, which #time_range reads.
      def takes_range
        argument :range, RANGE
        argument :from, FROM
        argument :to, TO
      end

      # A tool listed only while SQL queries are on, such as run_sql.
      def needs_sql_queries!
        @needs_sql_queries = true
      end

      def needs_sql_queries?
        @needs_sql_queries || false
      end

      # A tool listed only while the Factory is on (the Dispatcher URL is
      # set, Dispatcher.on?), such as list_memories, which reads the
      # Dispatcher.
      def needs_factory!
        @needs_factory = true
      end

      def needs_factory?
        @needs_factory || false
      end

      # An argument listed only while SQL queries are on, such as
      # create_monitor's sql. note, which needs the description given before,
      # is added to the tool's description only while they are on.
      def sql_argument(name, schema, note: nil)
        @description_without_sql ||= @description_value
        description([ @description_value, note ].compact.join(" "))
        argument(name, schema)
        @sql_arguments = sql_arguments + [ name.to_sym ]
      end

      def sql_arguments
        @sql_arguments || []
      end

      # The description and the input schema as the server lists them now.
      # While SQL queries are off, they do not have the SQL arguments and
      # their note. A call that gives one anyway is refused where it is saved
      # or run. The tool class itself is listed, so it keeps all its settings.
      def description_value
        sql_hidden? ? @description_without_sql : super
      end

      def input_schema_value
        return super unless sql_hidden?

        @input_schema_without_sql ||= MCP::Tool::InputSchema.new(
          { properties: properties.except(*sql_arguments), required: (required_arguments - sql_arguments).presence }.compact
        )
      end

      # A tool on the install's settings, for an instance admin only. An
      # OAuth token's server does not have it.
      def instance_admin_only!
        @instance_admin_only = true
      end

      def instance_admin_only?
        @instance_admin_only || false
      end

      # A read tool that reads nothing outside the one Project it is given,
      # or nothing at all. A token with a Project limit gets only these.
      def reads_one_project!
        @reads_one_project = true
      end

      def reads_one_project?
        @reads_one_project || false
      end

      # Whether the server lists the tool now.
      def listed?
        (!needs_sql_queries? || InstanceSetting.current.sql_queries_enabled?) &&
          (!needs_factory? || Dispatcher.on?)
      end

      private

      def properties
        @properties || {}
      end

      def required_arguments
        @required || []
      end

      # Whether the tool has SQL arguments that the server must not list now.
      def sql_hidden?
        sql_arguments.any? && !InstanceSetting.current.sql_queries_enabled?
      end
    end

    # request_url is the address the MCP request reached Console at.
    # signed_in_organization is the token's one Organization, or nil for an
    # API token with none. limited_project is an API token's Project limit
    # (mcp:read), or nil.
    attr_reader :user, :request_url, :arguments, :signed_in_organization, :limited_project

    def initialize(user:, request_url:, arguments: {}, signed_in_organization: nil, limited_project: nil)
      @user = user
      @request_url = request_url
      @arguments = arguments
      @signed_in_organization = signed_in_organization
      @limited_project = limited_project
    end

    # Console's URL, which the answers' links start with (PublicUrls).
    def console_url
      @console_url ||= PublicUrls.console_url(request_url)
    end

    # The tool's answer: what #run answers, or a tool error.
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

    # What the tool does, answered with #json or #text.
    def run
      raise NotImplementedError, "#{self.class} must define run"
    end

    private

    # The Organization the organization argument names, among the user's.
    # It may be left out when the user belongs to exactly one. Every tool on
    # an Organization asks for it here, so an Organization with Require
    # two-factor refuses a user without Two-factor here alone. An OAuth
    # token acts only in its Grant's Organization.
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

    # The Project the project argument names, in #organization. A token
    # with a Project limit reads only that Project.
    def project
      @project ||= begin
        found = organization.projects.find_by(slug: arguments[:project].to_s)
        if limited_project && found != limited_project
          raise ToolError, "This token reads only the Project #{limited_project.slug} in #{limited_project.organization.slug}."
        end

        found || raise(ToolError, "No Project #{arguments[:project]} in #{organization.slug}. list_projects lists them.")
      end
    end

    # A Query's leading source, such as ['shop'], as the chart editor reads it.
    SOURCE = /\A\s*\[\s*'(?:[^'\\]|\\.)*'\s*\]/

    # The Query with its leading source, if it has one, naming the Project of
    # slug instead, as the chart editor and the Monitor form do when a Chart's
    # or a Monitor's Project changes. EventStore refuses a Query whose source
    # names another Project's Logs.
    def with_source(query, slug)
      query.sub(SOURCE) { ChartRuns.bracketed(slug) }
    end

    # The range, from and to arguments as a TimeRange.
    def time_range
      @time_range ||= TimeRange.parse(range: arguments[:range], from: arguments[:from], to: arguments[:to])
    end

    # Runs the user's policy for record, as the UI does, and raises a tool
    # error when it refuses. doing says what was refused, such as "rotate a
    # Project's keys".
    def authorize!(record, query, doing)
      Pundit.authorize(user, record, query)
    rescue Pundit::NotAuthorizedError
      raise ToolError, "Only an Organization admin can #{doing}."
    end

    # Raises a tool error unless the user is an instance admin, who alone
    # reads or changes the install's settings (ADR 0015). doing says what was
    # refused, such as "send a test email".
    def require_instance_admin!(doing)
      raise ToolError, "Only an instance admin can #{doing}." unless user.instance_admin?
    end

    # The link to an install's settings page, such as :email_settings. The
    # page is under an Organization, so it's the user's first; nil with none.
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

    # Answers value as compact JSON, ending with its Console link.
    def json(value, link: nil)
      text(JSON.generate(value), link: link)
    end

    # Answers body, ending with its Console link.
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

    # EventStore's own message, which says the timeout and what to try, or a
    # generic one.
    def timed_out(error)
      return "The run was stopped at its timeout. Try a shorter range or a narrower Query." unless error.body.is_a?(Hash)

      "#{EventStore.error_text(error.body).upcase_first}."
    end
  end
end
