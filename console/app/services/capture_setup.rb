# frozen_string_literal: true

require "shellwords"

module CaptureSetup
  REPOSITORY = "Shankar1598/solid_trace"
  RELEASES = "https://github.com/#{REPOSITORY}/releases".freeze
  RAW = "https://raw.githubusercontent.com/#{REPOSITORY}".freeze
  # Claude Code clones only these folders of the repository.
  SPARSE_PATHS = [ ".claude-plugin", "cli/plugin" ].freeze
  RELEASE_TAG = /\Av\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?\z/
  MARKETPLACE = "solidtrace"
  PLUGIN = "solidtrace@#{MARKETPLACE}".freeze
  STATUS_COMMAND = "solidtrace capture status"
  PLUGIN_CHECK_COMMAND = "claude plugin list"
  NOT_A_RELEASE = "This instance runs %{version}, which is not a release. So the commands install the newest release, " \
                  "and the plugin commands step by step add the plugin of main."
  KEY_PLACEHOLDER = "<key>"

  module_function

  def props(organization:, version:, console_url:, ingest_url:)
    files = release_files(version)
    source = marketplace_source(version)
    project = organization.agent_project
    {
      on: project.present?,
      captured_repositories: project&.captured_repositories || [],
      version: version,
      version_note: (format(NOT_A_RELEASE, version: version) unless release?(version)),
      setup_command: setup_command(source, console_url, ingest_url),
      install_prompt: install_prompt(source, console_url, ingest_url),
      install_command: "curl -fsSL #{files}/install.sh | sh",
      plugin_commands: plugin_commands(source),
      plugin_check_command: PLUGIN_CHECK_COMMAND,
      managed_settings: JSON.pretty_generate(managed_settings(source)),
      login_command: "solidtrace login --ingest-url #{ingest_url} #{console_url}",
      status_command: STATUS_COMMAND,
      telemetry: project && telemetry(project, source, ingest_url),
    }
  end

  def setup_command(source, console_url, ingest_url)
    env = {
      SOLIDTRACE_AUTO_UPDATE: "1",
      SOLIDTRACE_VERSION: source[:ref],
      SOLIDTRACE_CONSOLE_URL: console_url,
      SOLIDTRACE_INGEST_URL: ingest_url,
    }.compact.map { |name, value| "#{name}=#{Shellwords.escape(value)}" }
    "curl -fsSL #{repository_files(source)}/cli/setup-claude-code.sh | #{env.join(" ")} sh"
  end

  def install_prompt(source, console_url, ingest_url)
    "Set up SolidTrace capture for Claude Code on this machine. " \
      "Read #{repository_files(source)}/cli/plugin/INSTALL.md and do its steps with these values: " \
      "version #{source[:ref] || "the newest release"}, Console URL #{console_url}, Ingest URL #{ingest_url}. " \
      "Turn on auto-update. " \
      "Tell me when I must do a step myself."
  end

  def repository_files(source)
    "#{RAW}/#{source[:ref] || "main"}"
  end

  # OTEL_LOG_USER_PROMPTS and OTEL_LOG_TOOL_DETAILS stay off: Claude Code
  # then sends prompt text and Bash commands, from every repository.
  def telemetry(project, source, ingest_url)
    key = project.project_keys.pick(:public_key)
    env = {
      CLAUDE_CODE_ENABLE_TELEMETRY: "1",
      OTEL_LOGS_EXPORTER: "otlp",
      OTEL_METRICS_EXPORTER: "otlp",
      OTEL_EXPORTER_OTLP_PROTOCOL: "http/protobuf",
      OTEL_EXPORTER_OTLP_ENDPOINT: ingest_url,
      OTEL_EXPORTER_OTLP_HEADERS: "Authorization=Bearer #{key || KEY_PLACEHOLDER}",
      OTEL_METRICS_INCLUDE_REPOSITORY: "1",
    }
    {
      user_settings: JSON.pretty_generate(env: env),
      managed_settings: JSON.pretty_generate(managed_settings(source).merge(env: env)),
      has_key: key.present?,
      project_slug: project.slug,
    }
  end

  def release?(version)
    RELEASE_TAG.match?(version.to_s)
  end

  def release_files(version)
    release?(version) ? "#{RELEASES}/download/#{version}" : "#{RELEASES}/latest/download"
  end

  def marketplace_source(version)
    { source: "github", repo: REPOSITORY, ref: (version if release?(version)), sparsePaths: SPARSE_PATHS }.compact
  end

  def plugin_commands(source)
    [
      "claude plugin marketplace add #{[ source[:repo], source[:ref] ].compact.join("#")} --sparse #{source[:sparsePaths].join(" ")}",
      "claude plugin install #{PLUGIN}"
    ]
  end

  # Claude Code's managed settings: the marketplace, and the plugin
  # force-enabled, so a person cannot turn it off. The first start of Claude
  # Code adds the marketplace and gets the plugin, and the plugin runs from
  # the next start.
  def managed_settings(source)
    {
      extraKnownMarketplaces: { MARKETPLACE => { source: source } },
      enabledPlugins: { PLUGIN => true },
    }
  end
end
