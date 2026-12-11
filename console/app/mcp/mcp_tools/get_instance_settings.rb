# frozen_string_literal: true

module McpTools
  class GetInstanceSettings < Base
    include InstanceSettingsTool

    description "The install's settings, as Console's Settings → Instance page shows them. editable: the settings " \
                "that apply at once, which update_instance_settings changes (SQL queries, the default Retention in " \
                "days of Logs and of traces' Spans for Projects that set none, log_all_reads to time every Log read, log_mcp_reads to time the MCP " \
                "server's Log reads while log_all_reads is off, send_console_issues and trace_console for whether " \
                "Console sends its own Issues and traces to the Meta Project, logs_text_match_budget_mb for the most " \
                "a Query that matches text may read before query_logs refuses it, logs_read_threads for the threads " \
                "ClickHouse may use for each Log read, 0 for its default of one per CPU core, local_cache_hours for the " \
                "hours Logs and Spans stay on local disk before they move to the bucket, with one, console_url and " \
                "ingest_url for the URLs links and DSNs use, null when blank, with the *_fallback { url, source } " \
                "a blank one uses). organizations: one row for each Organization of the install, { slug, " \
                "dispatcher_url, dispatcher_webhook_url }: dispatcher_url is the private API of the Organization's " \
                "Dispatcher, null when blank, and then the Organization's Factory parts that need it are hidden; " \
                "dispatcher_webhook_url is that Dispatcher's public webhook URL, which only the Factory Integration " \
                "provider uses, null when blank. sign_up: whether Sign-up is open; it changes only " \
                "from a shell on the server, with the command given. passkeys: whether Passkeys are offered, " \
                "{ offered: true, host, url } or { offered: false, reason }, from the Console URL (or CONSOLE_URL): " \
                "an https:// URL on a domain, or http://localhost; it changes only with the Console URL. restart_to_change: groups of settings Console " \
                "and EventStore read at start, each row naming its env var or event_store.yml key and whether it's " \
                "the default; a secret's value is only whether it's set. They're the install's, so they take no " \
                "Organization. Only an instance admin can; whoami says whether you are one."
    read_only!
    instance_admin_only!

    def run
      require_instance_admin!("read the instance settings")
      settings_answer
    end
  end
end
