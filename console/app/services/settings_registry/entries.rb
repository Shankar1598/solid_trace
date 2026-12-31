# frozen_string_literal: true

class SettingsRegistry
  module Entries
    NOT_ON = "Agent sessions are off. Set agent_sessions.captured_repositories first, which turns them on."
    TOKEN_STATES = { none: "unset", set: "set", unreadable: "unreadable" }.freeze
    PROJECT_REQUIRED = { base: [ "Turn on Agent sessions first." ] }.freeze

    module_function

    def all(instance)
      list = organization_entries + agent_session_entries
      list += instance_entries + email_entries + dispatcher_entries if instance
      list
    end

    def entry(**attributes)
      SettingsRegistry::Entry.new(**attributes)
    end

    def organization_entries
      [
        entry(
          key: "organization.name", scope: "organization", type: :string, role: :organization_admin,
          description: "The name of the Organization, as the pages and the messages of SolidTrace show it.",
          reader: ->(ctx) { ctx.organization.name },
          writer: ->(ctx, value, _confirmed) { save_organization(ctx, name: value) },
        ),
        entry(
          key: "organization.slug", scope: "organization", type: :string, role: :organization_admin,
          description: "The slug of the Organization, which is in the URL of each of its pages. Use only lowercase " \
                       "letters, numbers and hyphens. A change breaks the existing links to the Organization.",
          reader: ->(ctx) { ctx.organization.slug },
          writer: ->(ctx, value, _confirmed) {
            save_organization(ctx, slug: value).then do |outcome|
              outcome.done? ? SettingsRegistry::Outcome.done("The links with the old slug do not work now.") : outcome
            end
          },
        ),
        entry(
          key: "organization.require_two_factor", scope: "organization", type: :boolean, role: :organization_admin,
          description: "While it is on, members without Two-factor must set it up before they can open this " \
                       "Organization, and their API tokens are refused on it. Only an admin who has Two-factor can " \
                       "change it.",
          reader: ->(ctx) { ctx.organization.require_two_factor },
          allowed: ->(ctx) {
            "Only an admin who has Two-factor can change Require two-factor." unless ctx.organization.can_require_two_factor?(ctx.user)
          },
          writer: ->(ctx, value, _confirmed) { save_organization(ctx, require_two_factor: value) },
        ),
        entry(
          key: "organization.monitor_status_integration_id", scope: "organization", type: :integer, nullable: true,
          role: :organization_admin,
          description: "The id of the Integration that is told when the Monitors of the Organization do not run " \
                       "for 10 minutes, and when they run again. It must be a Slack, PagerDuty or email " \
                       "Integration. null chooses None: the Monitors list then still shows each Monitor that does " \
                       "not run. The Integrations of each Monitor are not told.",
          reader: ->(ctx) { ctx.organization.monitor_status_integration_id },
          choices: ->(ctx) { IntegrationOptionSerializer.list(ctx.organization.monitor_status_integration_options) },
          writer: ->(ctx, value, _confirmed) { save_organization(ctx, monitor_status_integration_id: value) },
        ),
        entry(
          key: "organization.test_runs_access", scope: "organization", type: :string_list, role: :organization_admin,
          description: "Who can open the Test runs pages and use the test run tools: a list of the emails of members, " \
                       "or [\"all\"] for each member. An empty list, as at the start, gives nobody access, not even " \
                       "an admin. Console has no page for this setting. The Logs of the test runs stay open to each member.",
          reader: ->(ctx) { ctx.organization.test_runs_access },
          writer: ->(ctx, value, _confirmed) { save_organization(ctx, test_runs_access: value) },
        )
      ]
    end

    def agent_session_entries
      [
        entry(
          key: "agent_sessions.captured_repositories", scope: "agent_sessions", type: :string_list,
          role: :organization_admin, needs_confirm: true,
          description: "Only the Agent sessions in these repositories upload. Each entry is host/workspace/name, or " \
                       "host/workspace/* for each repository of a workspace. A new entry needs the confirm of the " \
                       "capture notice: \"#{AgentSessionsSettings::NOTICE}\". The first entries turn Agent sessions " \
                       "on, and a removed entry stops the upload from the next request.",
          reader: ->(ctx) { ctx.agent_project&.captured_repositories || [] },
          writer: ->(ctx, value, confirmed) { save_captured_repositories(ctx, value, confirmed) },
        ),
        entry(
          key: "agent_sessions.task_list_repositories", scope: "agent_sessions", type: :string_list,
          role: :organization_admin,
          description: "Agents in these repositories are told to keep a list of their work, which " \
                       "list_agent_sessions and get_agent_session give. Each entry must be a captured repository.",
          reader: ->(ctx) { ctx.agent_project&.task_list_repositories || [] },
          writer: ->(ctx, value, _confirmed) {
            with_project(ctx) { |project| from_service(AgentSessionsSettings.save_task_lists(project: project, entries: value)) }
          },
        ),
        entry(
          key: "agent_sessions.artifact_retention_days", scope: "agent_sessions", type: :integer, min: 1,
          max: Project::ARTIFACT_RETENTION_MAX_DAYS, role: :organization_admin,
          description: "How many days each screenshot and video that an agent uploads to prove a PR is kept. Then " \
                       "it is deleted, and its link says when. A change applies to the files already uploaded. " \
                       "EventStore deletes older files once a day.",
          reader: ->(ctx) { ctx.agent_project&.artifact_retention_days },
          writer: ->(ctx, value, _confirmed) {
            with_project(ctx) { |project| from_service(AgentSessionsSettings.save_artifact_retention(project: project, days: value)) }
          },
        ),
        entry(
          key: "agent_sessions.bitbucket_token", scope: "agent_sessions", type: :secret, role: :organization_admin,
          description: "Every 10 minutes, Console reads from Bitbucket Cloud whether each PR of the Review records " \
                       "is open, merged or closed. This token lets it read the PRs: a repository access token with " \
                       "Pull requests: Read, or the API token of a person, with the email in " \
                       "agent_sessions.bitbucket_email. Without it, Console does not read the Bitbucket PRs. Console " \
                       "does not show the token again. null removes the token and the email.",
          reader: ->(ctx) { token_state(ctx, :bitbucket_token) },
          writer: ->(ctx, value, _confirmed) { save_forge_token(ctx, "bitbucket", value) },
        ),
        entry(
          key: "agent_sessions.bitbucket_email", scope: "agent_sessions", type: :string, nullable: true,
          role: :organization_admin,
          description: "The email of the person whose API token is in agent_sessions.bitbucket_token (Basic " \
                       "authentication). Leave it empty for a repository access token (Bearer authentication).",
          reader: ->(ctx) { ctx.agent_project&.bitbucket_email },
          writer: ->(ctx, value, _confirmed) {
            with_project(ctx) { |project| from_service(AgentSessionsSettings.save_bitbucket_email(project: project, email: value)) }
          },
        ),
        entry(
          key: "agent_sessions.github_token", scope: "agent_sessions", type: :secret, role: :organization_admin,
          description: "Every 10 minutes, Console reads from GitHub whether each PR of the Review records is open, " \
                       "merged or closed. This token can read the pull requests of the repositories. Without it, " \
                       "Console reads the PRs of public repositories only. Console does not show the token again. " \
                       "null removes the token.",
          reader: ->(ctx) { token_state(ctx, :github_token) },
          writer: ->(ctx, value, _confirmed) { save_forge_token(ctx, "github", value) },
        ),
        entry(
          key: "agent_sessions.pr_states_last_good_read", scope: "agent_sessions", type: :string, role: :organization_admin,
          description: "When Console last read the state of a PR with no error, as an ISO 8601 time. null: no good " \
                       "read yet. It is a fact: it can not change.",
          reader: ->(ctx) { ctx.agent_project && AgentSessionsSettings.pr_states(ctx.agent_project)[:checked_at] },
        ),
        entry(
          key: "agent_sessions.pr_states_errors", scope: "agent_sessions", type: :integer, role: :organization_admin,
          description: "How many PRs of the Review records have an error on their last read. The page of the Review " \
                       "record of each PR shows its error. It is a fact: it can not change.",
          reader: ->(ctx) { ctx.agent_project && AgentSessionsSettings.pr_states(ctx.agent_project)[:errors] },
        )
      ]
    end

    INSTANCE_FIELDS = [
      [ :sql_queries_enabled, :boolean, nil, nil,
        "#{InstanceSetting::SQL_QUERIES_DESCRIPTION.squish}" ],
      [ :default_log_retention_days, :integer, 1, nil,
        "Whole days that the Projects with no Retention of their own keep Logs. The next Retention run of EventStore " \
        "deletes their older Logs." ],
      [ :default_trace_retention_days, :integer, 1, nil,
        "Whole days that the Projects with no trace Retention of their own keep the Spans of traces. The next " \
        "Retention run of EventStore deletes older Spans." ],
      [ :logs_text_match_budget_mb, :integer, 0, nil,
        "The most that a Query which matches text (search, contains, startswith or =~ on message, or a function of " \
        "message) may read, in MiB of Logs over its range and the files that its filters on service and file keep. " \
        "The Logs explorer and the MCP server refuse a Query over it, with narrower ways to run it. Dashboard " \
        "Charts and Monitors are never refused. 0 refuses no Query. It applies from the next Query." ],
      [ :logs_read_threads, :integer, 0, 64,
        "The threads that ClickHouse may use for each Log read: Queries, histograms, Fields, Monitors, traces and " \
        "Transactions, not SQL queries. More threads read the bucket faster but use more CPU, which ingest shares. " \
        "0 is the default of ClickHouse: one thread for each CPU core. It applies from the next read." ],
      [ :local_cache_hours, :integer, 0, 720,
        "How long Logs and Spans stay on local disk before they move to the bucket. 0 moves each part once stored. " \
        "It does nothing when EventStore has no bucket. It applies within a minute. #{InstanceSetting::LOCAL_CACHE_HOURS_WARNING} " \
        "Tell the person this before you change it." ],
      [ :log_all_reads, :boolean, nil, nil,
        "true times every Log read and its SQL, and keeps them in the Project of the Meta Organization, to " \
        "investigate slowness." ],
      [ :log_mcp_reads, :boolean, nil, nil,
        "true times the Log reads of the MCP server and their SQL. The tool calls are always timed. It applies " \
        "only while log_all_reads is off, as log_all_reads times these reads too." ],
      [ :send_console_issues, :boolean, nil, nil,
        "true sends the own errors of Console, of its server and of its pages in the browser, to its Sentry DSN, the " \
        "Project of the Meta Organization, where they become Issues. false sends none, from the next Event." ],
      [ :trace_console, :boolean, nil, nil,
        "true traces the share of the requests and jobs of Console that SENTRY_TRACES_SAMPLE_RATE gives, into the " \
        "Project of the Meta Organization. false traces none. When SENTRY_TRACES_SAMPLE_RATE is not set, Console " \
        "traces nothing, whatever this says." ]
    ].freeze

    def instance_entries
      fields = INSTANCE_FIELDS.map do |name, type, min, max, description|
        instance_entry("instance.#{name}", name, type, description, min: min, max: max)
      end
      fields + [
        instance_entry("instance.console_url", :console_url, :string,
          "Where people reach Console, as http(s)://host[:port] with no path. Emails, invite links, the MCP URL and " \
          "the links of the MCP server use it from the next one. It starts with http:// or https:// as Console " \
          "runs without or with HTTPS: this changes only with CONSOLE_URL in deploy/.env and a restart. A change " \
          "signs out every Signed-in client (the MCP clients that signed in through the browser). API tokens keep " \
          "working. A change to another host stops the Passkeys that were made for the current host: the change is " \
          "refused with the count of Passkeys and users until you confirm. Tell the person the counts, and confirm " \
          "only when they agree. An empty string clears it, and Console then uses CONSOLE_URL, then the address of " \
          "the request.", nullable: true),
        instance_entry("instance.ingest_url", :ingest_url, :string,
          "Where SDKs and shippers send, as http(s)://host[:port][/path]. DSNs, the Logs snippets and the MCP tool " \
          "get_project_setup use it at once. The DSNs that are in apps already do not change. An empty string " \
          "clears it, and Console then uses PUBLIC_INGEST_URL, then its own host at port 4000.", nullable: true),
        instance_entry("instance.redaction_patterns", :redaction_patterns, :string_list,
          "Extra Redaction patterns, as Go regular expressions (RE2). The value is the whole list. Before EventStore " \
          "stores a transcript of an Agent session, each character that a pattern matches becomes *, so the length " \
          "of each line stays the same. These defaults are always on: #{InstanceSetting::REDACTION_DEFAULTS}. A " \
          "pattern must not be able to match a quote or a backslash, so .+ and [^ ]+ are refused: use a class such " \
          "as [A-Za-z0-9_-]+. A pattern reads each line as raw JSON text, so \\b sees the n of a \\n escape as a " \
          "letter: start a pattern with its fixed prefix instead. It applies from the next upload. Stored " \
          "transcripts do not change. An empty list removes the extra patterns.")
      ]
    end

    def instance_entry(key, attribute, type, description, min: nil, max: nil, nullable: false)
      entry(
        key: key, scope: "instance", type: type, min: min, max: max, nullable: nullable, role: :instance_admin,
        description: description,
        reader: ->(_ctx) { InstanceSetting.current.public_send(attribute) },
        writer: ->(_ctx, value, confirmed) { save_instance(attribute, value, confirmed) },
      )
    end

    def email_entries
      email = lambda do |attribute, type, description, **options|
        entry(
          key: "instance.#{attribute}", scope: "instance", type: type, role: :instance_admin, description: description,
          reader: ->(_ctx) { email_value(attribute) },
          writer: ->(_ctx, value, _confirmed) { save_email(attribute, value) }, **options
        )
      end
      [
        email.call(:smtp_address, :string,
          "The SMTP host that Console sends the email of every Organization with, such as smtp.example.com. It is " \
          "your email provider, or a service such as Amazon SES or Postmark. Empty: Console sends no email.",
          nullable: true),
        email.call(:smtp_port, :integer,
          "The SMTP port. Port 465 uses TLS. Any other port uses STARTTLS when the server offers it.", min: 1, max: 65_535),
        email.call(:smtp_username, :string,
          "The username to sign in to the SMTP server with. Empty if the server takes mail without a sign-in. " \
          "Clearing it clears the password too.", nullable: true),
        email.call(:smtp_password, :secret,
          "The password of the SMTP server. Console does not show it again. null removes it. If the state is " \
          "unreadable, the secret of Console changed: give the password again."),
        email.call(:mail_from, :string,
          "The sender: an address or domain that your provider lets you send from, with or without a name, such as " \
          "SolidTrace <alerts@example.com>. It is needed when the SMTP host is set.", nullable: true)
      ]
    end

    def dispatcher_entries
      Organization.order(:slug).pluck(:slug).flat_map do |slug|
        Organization::DISPATCHER_URL_FORMATS.keys.map do |attribute|
          entry(
            key: "instance.dispatchers.#{slug}.#{attribute}", scope: "instance", type: :string, nullable: true,
            role: :instance_admin, description: DISPATCHER_TEXT.fetch(attribute),
            reader: ->(_ctx) { Organization.find_by(slug: slug)&.public_send(attribute) },
            writer: ->(_ctx, value, _confirmed) { save_dispatcher(slug, attribute, value) },
          )
        end
      end
    end

    DISPATCHER_TEXT = {
      dispatcher_url: "The private API of the Dispatcher of this Organization, http(s)://host[:port][/path], as " \
                      "the server of Console reaches it. Console calls it as the user who uses the Factory, with a " \
                      "token that works for 5 minutes and has only the factory scope. The parts of the Factory that " \
                      "need the Dispatcher show only while it is set. A change to another URL ends the sign-ins of " \
                      "the Organization. An empty string clears it.",
      dispatcher_webhook_url: "The public webhook URL of the Dispatcher (its DISPATCHER_WEBHOOK_URL), " \
                              "http(s)://host[:port][/path], for an install where the server of Console has no " \
                              "private path to the Dispatcher. Only the Factory Integration provider uses it: it " \
                              "then sends to /webhooks/generic/<sender id> under this URL, not under the " \
                              "dispatcher_url. An empty string clears it.",
    }.freeze

    def save_organization(ctx, attributes)
      organization = ctx.organization
      return SettingsRegistry::Outcome.done if organization.update(attributes)

      errors = organization.errors.to_hash
      organization.restore_attributes
      SettingsRegistry::Outcome.refused(errors)
    end

    def from_service(result)
      result.done? ? SettingsRegistry::Outcome.done : SettingsRegistry::Outcome.refused(result.errors)
    end

    def with_project(ctx)
      project = ctx.agent_project
      project ? yield(project) : SettingsRegistry::Outcome.refused(PROJECT_REQUIRED)
    end

    def save_captured_repositories(ctx, entries, confirmed)
      project = ctx.agent_project
      if project
        from_service(AgentSessionsSettings.save(project: project, user: ctx.user, entries: entries, confirmed: confirmed))
      else
        result = AgentSessionsSettings.turn_on(organization: ctx.organization, user: ctx.user, entries: entries, confirmed: confirmed)
        return SettingsRegistry::Outcome.refused(result.errors) unless result.done?

        ctx.organization.association(:agent_project).reset
        SettingsRegistry::Outcome.done("Agent sessions are on now.")
      end
    end

    def token_state(ctx, attribute)
      project = ctx.agent_project
      project ? TOKEN_STATES.fetch(project.forge_token_status(attribute)) : "unset"
    end

    def save_forge_token(ctx, forge, token)
      with_project(ctx) do |project|
        if token.nil?
          from_service(AgentSessionsSettings.remove_forge_token(project: project, forge: forge))
        else
          from_service(AgentSessionsSettings.save_forge_token(project: project, forge: forge, token: token,
            email: project.bitbucket_email))
        end
      end
    end

    def save_instance(attribute, value, confirmed)
      settings = InstanceSetting.current
      return SettingsRegistry::Outcome.done if settings.update_editable({ attribute => value }, confirm_passkeys_stop_working: confirmed)

      errors = settings.errors.to_hash
      errors[:passkeys_stop_working] = errors.delete(:base) if settings.errors.of_kind?(:base, :passkeys_stop_working)
      SettingsRegistry::Outcome.refused(errors)
    end

    def email_value(attribute)
      settings = InstanceSetting.current
      return settings.public_send(attribute) unless attribute == :smtp_password
      return "unset" unless settings.smtp_password_saved?

      settings.smtp_password_readable? ? "set" : "unreadable"
    end

    def save_email(attribute, value)
      settings = InstanceSetting.current
      settings.update_column(:smtp_password, nil) if attribute == :smtp_password && settings.persisted? &&
        settings.smtp_password_saved? && !settings.smtp_password_readable?
      saved = if attribute == :smtp_password && value.nil?
        settings.update_email({}, clear_password: true)
      else
        settings.update_email({ attribute => value })
      end
      saved ? SettingsRegistry::Outcome.done : SettingsRegistry::Outcome.refused(settings.errors.to_hash)
    end

    def save_dispatcher(slug, attribute, value)
      change = Organization.save_dispatcher_urls([ { slug: slug, attribute => value } ])
      return SettingsRegistry::Outcome.done if change.saved?

      SettingsRegistry::Outcome.refused(change.problems.transform_keys { |key| key.delete_prefix("#{slug}.").to_sym })
    end
  end
end
