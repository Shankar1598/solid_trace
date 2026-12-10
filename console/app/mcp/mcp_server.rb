# frozen_string_literal: true

# The MCP server one request talks to (McpController): Console's tools, acting
# as the user whose API token the request presents.
module McpServer
  # Every tool, in the order tools/list gives them. A tool is a class under
  # McpTools (see McpTools::Base), and listing it here puts it on the server.
  TOOLS = [
    McpTools::Whoami,
    McpTools::ListProjects,
    McpTools::GetOverview,
    McpTools::QueryLogs,
    McpTools::GetLog,
    McpTools::ListFields,
    McpTools::QueryLanguageReference,
    McpTools::RunSql,
    McpTools::ListTransactions,
    McpTools::GetTransaction,
    McpTools::GetLogTransform,
    McpTools::PreviewLogTransform,
    McpTools::UpdateLogTransform,
    McpTools::ListDashboards,
    McpTools::GetDashboard,
    McpTools::CreateDashboard,
    McpTools::UpdateDashboard,
    McpTools::DeleteDashboard,
    McpTools::AddSection,
    McpTools::UpdateSection,
    McpTools::DeleteSection,
    McpTools::AddChart,
    McpTools::UpdateChart,
    McpTools::DeleteChart,
    McpTools::GetChartData,
    McpTools::ListMonitors,
    McpTools::GetMonitor,
    McpTools::CreateMonitor,
    McpTools::UpdateMonitor,
    McpTools::DeleteMonitor,
    McpTools::RunMonitor,
    McpTools::ListIntegrations,
    McpTools::SetMonitorStatusIntegration,
    McpTools::ListIssues,
    McpTools::GetIssue,
    McpTools::GetTrace,
    McpTools::ListAgentSessions,
    McpTools::GetAgentSession,
    McpTools::ListReviewRecords,
    McpTools::GetReviewRecord,
    McpTools::ListArtifacts,
    McpTools::GetArtifact,
    McpTools::SubmitSkillFeedback,
    McpTools::ListSkillFeedback,
    McpTools::UpdateSkillFeedback,
    McpTools::ListRuns,
    McpTools::GetRun,
    McpTools::StartRun,
    McpTools::HandBackRun,
    McpTools::MessageRun,
    McpTools::InterruptRun,
    McpTools::StopRun,
    McpTools::ListMemories,
    McpTools::GetMemory,
    McpTools::CreateMemory,
    McpTools::UpdateMemory,
    McpTools::DeleteMemory,
    McpTools::UpdateIssue,
    McpTools::AddComment,
    McpTools::CreateProject,
    McpTools::UpdateProject,
    McpTools::GetProjectSetup,
    McpTools::CreateKey,
    McpTools::RotateKey,
    McpTools::DeleteKey,
    McpTools::ListMembers,
    McpTools::InviteMember,
    McpTools::GetEmailSettings,
    McpTools::UpdateEmailSettings,
    McpTools::SendTestEmail,
    McpTools::GetInstanceSettings,
    McpTools::UpdateInstanceSettings
  ].freeze

  INSTRUCTIONS = <<~TEXT
    SolidTrace keeps Projects' Logs and Issues, and Organizations' Dashboards and Monitors.
    You act as the user whose API token you sent, with their role in each Organization.
    whoami lists your Organizations, and list_projects an Organization's Projects, with descriptions that say which to query.
    get_overview answers how much an Organization's Projects sent and store, how fast, how healthy, and what that volume would cost elsewhere.
    query_logs runs a Query on a Project's Logs; list_fields lists the names a Query reads, and query_language_reference explains the language.
    list_transactions lists a Project's traced requests and jobs by the time they take, and get_transaction finds where one's time goes.
    get_issue's trace_logs finds an Event's Logs, and get_trace a trace's Spans, Issues and Logs across the Organization's Projects.
    list_agent_sessions lists the recorded Agent sessions of coding agents, and get_agent_session reads one's timeline in pages, or searches it.
    list_review_records lists the Review record of each PR, and get_review_record reads one, with its findings in pages: each finding of its reviews, every decision on it, and what the reviews missed.
    list_artifacts lists the Artifacts that agents uploaded to prove their PRs, by Agent session, and get_artifact reads one, with the text of a Markdown file or an HTML page.
    list_runs lists the factory's Runs, and get_run reads one Run's Executions, report and events.
    submit_skill_feedback sends a Skill feedback report when an output of a skill did not help its reader, list_skill_feedback lists the reports with their counts, and update_skill_feedback adds a note to a report, closes it or opens it again.
    An answer ends with a link to the Console page that shows it, for the user to open.
  TEXT

  # The instructions' line for the tools that exist only while the Factory is on.
  FACTORY_INSTRUCTIONS = <<~TEXT
    list_memories lists the Factory memory that the Runs of each Project keep, and get_memory reads one file with its history.
    create_memory, update_memory and delete_memory change the files, as a person does on the Factory memory page.
    start_run starts a Run of a Project, also in a terminal that you attach to (interactive), and hand_back_run hands a taken-over Run back to the agent.
    message_run, interrupt_run and stop_run message, interrupt and stop a Run, as the CLI does.
    To know when a Run needs the person, run `solidtrace wait RUN_ID...` as a background command, if you can run shell commands.
    The wait ends when a Run waits on a person, is done, failed or stopped, or is closed. It prints each of those Runs.
    Then run the wait again. Keep the id of each Run that you answered with message_run. Take out the id of each other Run that it printed: else the next wait ends at once.
    If the command is not found or fails, tell the person what it printed. get_run reads the state of a Run at any time.
  TEXT

  # A server for one request, with the tools listed now: one that needs SQL
  # queries, or an argument that does, only while they're on. request_url
  # is the address the request reached Console at, which the tools' links
  # fall back to (PublicUrls).
  #
  # organization is an OAuth token's one Organization: the tools then act
  # only in it, and the install's settings tools are not on the server, as
  # the user approved acting in one Organization only.
  #
  # read_only is for a token with mcp:read and not mcp: the server then has
  # only the read tools, so no write tool can run.
  #
  # project is the Project limit of such a token, such as an Issue Run's
  # token: the server then has only the read tools that read nothing
  # outside one Project (McpTools::Base.reads_one_project!), in its
  # Organization, and each refuses another Project. So the token reads no
  # other Project, the Agent Project included.
  def self.build(user:, request_url:, organization: nil, read_only: false, project: nil)
    organization = project.organization if project
    tools = TOOLS.select(&:listed?)
    tools = tools.reject(&:instance_admin_only?) if organization
    tools = tools.select(&:read_only?) if read_only || project
    tools = tools.select(&:reads_one_project?) if project
    instructions = INSTRUCTIONS
    instructions += FACTORY_INSTRUCTIONS if Dispatcher.on?
    instructions += "This token reads only the Project #{project.slug} in #{organization.slug}.\n" if project
    MCP::Server.new(
      name: "solidtrace",
      title: "SolidTrace",
      instructions: instructions,
      tools: tools,
      server_context: { user: user, request_url: request_url, organization: organization, project: project },
    )
  end
end
