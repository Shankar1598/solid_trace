# frozen_string_literal: true

# A Run of the Dispatcher's Run endpoint, with the names that the Run page and get_run use.
class RunView
  TIMEOUT_SECONDS = 10
  INTERVENTIONS = %w[message_accepted interrupt stop take_over account_switched continue].freeze
  DISPATCHER = "dispatcher"
  STOPPABLE = %w[queued running taken_over waiting_on_person waiting_on_account_limit].freeze
  REPORT_FILE = "artifacts/report.md"
  SESSION_NOT_RECORDED = "The Agent session of this report is not recorded"
  IMAGE_TYPES = %w[.png .jpg .jpeg .gif .webp].freeze
  DETAILS = {
    "message_accepted" => "message.text", "interrupt" => "message.text", "execution_ended" => "execution.reason",
    "report" => "report.outcome", "pr_opened" => "run.pr.url", "pr_outcome" => "run.pr.outcome",
    "logs_not_sent" => "logs.reason",
  }.freeze
  OUTCOME_ROW = "outcome_row"
  CHECK_KEYS = %w[name command exit_status passed started_at head_commit clean].freeze
  # The Run Logs' times come from the agent VM's clock, and the last ones
  # arrive after the end of their Execution.
  LOGS_MARGIN = 1.minute
  VM_COMMANDS = %i[attach shell root_shell herdr_via].freeze
  # Each step of a dev environment's start, with the field of an Execution that says when the step ended. The first
  # step is the Run's own.
  START_STEPS = {
    "queued" => nil, "VM ready" => "started_at", "cloned" => "cloned_at", "setup returned" => "setup_at", "shell ready" => "ready_at",
  }.freeze

  attr_reader :organization, :id

  # The read has the Run with its detail, or the state that says why Console has none.
  def self.read(user:, organization:, id:)
    DispatcherRead.of(user: user, organization: organization, needs: "detail", limits: Dispatcher::SHORT) do |dispatcher|
      dispatcher.run(id, detail: true)
    end
  end

  # A check with no exit status did not pass.
  def self.passed?(check)
    !check["exit_status"].nil? && check["exit_status"].to_i.zero?
  end

  def self.dispatcher_run(user:, organization:, id:)
    Dispatcher.new(user: user, organization: organization, limits: Dispatcher::SHORT).run(id) || {}
  end

  def self.data_disk(dispatcher_run)
    disk = dispatcher_run["data_disk"]
    return nil unless disk.is_a?(Hash)

    { name: disk["name"], run: disk["run"], new: disk["new"] == true, used: disk["used"] == true, next: disk["next"] == true,
      deletes_at: disk["deletes_at"], deleted_at: disk["deleted_at"] }
  end

  def self.board(dispatcher_run)
    changes = Array(dispatcher_run["not_applied"]).map { |c| board_change(c) }
    tickets = Array(dispatcher_run["tickets"])
    ids = tickets.map { |t| t["id"] }
    {
      active: dispatcher_run["active"] == true, stage: dispatcher_run["stage"].to_s, head_commit: dispatcher_run["head_commit"].to_s,
      tickets: tickets.map { |t| board_ticket(t, changes.select { |c| c[:ticket] == t["id"] }) },
      not_applied: changes.reject { |c| ids.include?(c[:ticket]) },
      would_refuse: Array(dispatcher_run["would_refuse"]).map { |r| board_refusal(r) },
      subagents: Array(dispatcher_run["subagents"]),
    }
  end

  def self.board_ticket(ticket, changes)
    check = ticket["last_check"]
    { id: ticket["id"], title: ticket["title"], stage: ticket["stage"], fail_count: ticket["fail_count"].to_i,
      contract_commits: Array(ticket["contract_commits"]), test_commands: Array(ticket["test_commands"]),
      last_check: check.is_a?(Hash) ? { "name" => "", "clean" => false }.merge(check.slice(*CHECK_KEYS).compact) : nil,
      not_applied: changes }
  end

  def self.board_change(change)
    { ticket: change["ticket"].to_s, event: change["event"], from: change["from"].to_s, to: change["to"].to_s,
      reason: change["reason"].to_s, actor: change["actor"], at: change["at"] }
  end

  def self.board_refusal(row)
    { execution_id: row["execution_id"], head_commit: row["head_commit"], open_tickets: Array(row["open_tickets"]),
      no_check_passed: row["no_check_passed"] == true,
      missing: Array(row["missing"]).map { |item| item.slice("item", "text", "repair") },
      refuses: row["refuses"] == true, refused: row["refused"] == true, at: row["at"] }
  end

  # answer is the Dispatcher's Run with its detail. With none, the view is of a Run of which Console knows the id only.
  def initialize(organization:, id:, answer: nil)
    @organization = organization
    @id = id
    @answer = answer || {}
    @detail = @answer["detail"] || {}
  end

  def project
    organization.agent_project
  end

  def to_h(&paths)
    env = environment
    {
      run: run, project: run_project, executions: executions, events: events, events_missing: events_missing,
      interventions: events.select { |e| e[:intervention] }, report: report_h(paths),
      agent_sessions: agent_session_ids.map { |s| { id: s, path: paths.call(:agent_session, s) } },
      take_over: env ? nil : take_over, environment: env, logs: logs_link,
      commands: env ? environment_commands : commands,
    }
  end

  def run
    @run ||= @detail["row"] ? RunRow.of(@detail["row"]).merge("model" => @answer["model"].to_s, "effort" => @answer["effort"].to_s) : empty_run
  end

  def stoppable?
    !run["closed"] && STOPPABLE.include?(run["state"])
  end

  def executions
    @executions ||= Array(@answer["executions"]).filter_map { |e| execution(e) if e["started_at"] || e["ended_at"] }
  end

  def agent_session_ids
    Array(@detail["sessions"])
  end

  # The run events as the Dispatcher keeps them, without the first events_missing.
  def stored_events
    Array(@detail["events"])
  end

  def events_missing
    @detail["events_missing"].to_i
  end

  # Only get_run gives the outcome row. The Run page does not show it.
  def outcome
    @detail["outcome"]
  end

  def events
    @events ||= stored_events.reject { |event| event["event.kind"] == OUTCOME_ROW }.map do |event|
      kind = event["event.kind"].to_s
      {
        seq: event["run.seq"], time: event["time"], kind: kind, state: event["run.state"], reason: event["run.reason"].presence,
        actor: actor(event), intervention: intervention?(kind, event), detail: detail(kind, event),
      }
    end
  end

  # The open Execution of a person, also before it starts.
  def take_over
    return nil unless run["state"] == "taken_over"

    open = Array(@answer["executions"]).reverse.find { |e| e["taken_over_by"] && !e["ended_at"] }
    return nil unless open

    { vm: open["vm"].presence, attach: open["attach"].presence, by: person(open["taken_over_by"]) }
  end

  def environment
    return nil unless run["run_kind"] == RunKind::ENVIRONMENT

    live = run["state"] == "taken_over" ? executions.find { |e| e[:live] } : nil
    { **VM_COMMANDS.index_with { |name| live&.dig(name) }, ready: !!live && live[:ready], start_steps: start_steps }
  end

  def last_report
    Array(@detail["reports"]).last
  end

  def artifact_session(path)
    report = Array(@detail["reports"]).reverse.find do |r|
      r["session_id"].present? && (path == REPORT_FILE || Array(r["artifacts"]).include?(path))
    end
    report && report["session_id"]
  end

  # Without the Agent session of a report, Console cannot find the report's files.
  def artifacts_note(report)
    return nil if report["session_id"].present? || Array(report["artifacts"]).empty?

    "#{SESSION_NOT_RECORDED}, so its files cannot open."
  end

  # The Project, the Query and the range that read the Run Logs. The range
  # covers each Execution of the Run that had [logs], and the Project is the
  # newest one's. nil: no Execution had [logs].
  def logs
    had = executions.select { |e| e[:start] && e[:logs_project] }
    return nil if had.empty?

    to = had.any? { |e| e[:live] } ? Time.current : had.map { |e| Time.iso8601(e[:end] || run["time"]) }.max
    { project: had.last[:logs_project], query: "where run_id == \"#{id}\"",
      from: (Time.iso8601(had.first[:start]) - LOGS_MARGIN).utc.iso8601(3), to: (to + LOGS_MARGIN).utc.iso8601(3) }
  end

  private

  def execution(e)
    start, finish = e.values_at("started_at", "ended_at")
    {
      id: e["id"], start: start, end: finish, reason: e["end_reason"].presence || e["machine_lost"].presence,
      exit_code: e["exit_code"], account: e["account"].presence, vm: e["vm"].presence, form: e["form"].presence || "headless",
      attach: e["attach"].presence, **e.slice("shell", "root_shell", "herdr_via").compact_blank.symbolize_keys,
      actor: e.dig("taken_over_by", "name").present? ? person(e["taken_over_by"]) : run["actor"],
      duration_seconds: start && finish ? (Time.iso8601(finish) - Time.iso8601(start)).round : nil,
      logs_project: e["logs_project"].presence, ready: e["ready_at"].present?, live: !!start && !finish && !run["closed"],
    }
  end

  def start_steps
    before = nil
    START_STEPS.filter_map do |name, field|
      time = field ? Array(@answer["executions"]).filter_map { |e| e[field] }.first : @answer["created_at"]
      next unless time

      at = Time.iso8601(time)
      seconds = before && (at - before).round
      before = at
      { name: name, time: time, seconds: seconds }
    end
  end

  def person(person)
    { kind: person["kind"].to_s, id: person["id"].to_s, name: person["name"].to_s }
  end

  def detail(kind, event)
    return "#{event['account.old']} to #{event['account.new']}" if kind == "account_switched" && event["account.new"].present?
    return logs_stopped(event) if kind == "logs_stopped"
    return plugins(event) if kind == "plugins"
    return harness_loaded(event) if kind == "harness_loaded"

    DETAILS[kind] && event[DETAILS[kind]].presence
  end

  def plugins(event)
    loaded, failed = event.values_at("plugins.loaded", "plugins.failed").map(&:presence)
    [ loaded && "loaded #{loaded}", failed && "failed #{failed}" ].compact.join("; ").presence
  end

  def harness_loaded(event)
    model, effort, plugins, skills, agents =
      event.values_at("harness.model", "harness.effort", "harness.plugins", "harness.skills", "harness.agents").map(&:presence)
    [ "model #{model || 'unknown'}, effort #{effort || 'not given by the factory'}", plugins && "plugins #{plugins}",
      skills && "skills #{skills}", agents && "agents #{agents}" ].compact.join("; ")
  end

  def logs_stopped(event)
    seconds = event["logs.drain_seconds"]
    [ seconds && "Vector stopped after #{seconds.to_f.round(1)} s", event["logs.reason"].presence ].compact.join(": ").presence
  end

  def logs_link
    found = logs
    return nil unless found

    project = organization.projects.find_by(slug: found[:project])
    path = project && Rails.application.routes.url_helpers.project_logs_path(project, org_slug: organization.slug,
      from: found[:from], to: found[:to], mode: "query", q: found[:query])
    { project: found[:project], path: path }
  end

  def intervention?(kind, event)
    INTERVENTIONS.include?(kind) && event["actor.kind"] != DISPATCHER && event["run.started_interactive"] != true
  end

  def actor(event)
    { kind: event["actor.kind"].to_s, id: event["actor.id"].to_s, name: event["actor.name"].to_s }
  end

  def run_project
    slug = run["project"].presence
    found = slug && organization.projects.find_by(slug: slug)
    found ? { name: found.name, slug: found.slug } : nil
  end

  def empty_run
    {
      "id" => id, "time" => nil, "time_estimated" => false, "run_kind" => "", "state" => "", "reason" => "", "project" => "",
      "repository" => "", "folder" => "", "base_branch" => "", "trigger" => "", "title" => "", "model" => "", "effort" => "",
      "actor" => { "kind" => "", "id" => "", "name" => "" }, "pr" => { "url" => "", "outcome" => "" },
      "executions" => 0, "stage" => "", "tickets" => nil, "tickets_done" => nil, "active" => false, "closed" => false,
      "subagents" => [],
    }
  end

  def commands
    { message: "solidtrace message #{id} \"<your message>\"", take_over: "solidtrace take-over #{id}",
      hand_back: "solidtrace hand-back #{id} \"<your message>\"", stop: "solidtrace stop #{id}" }
  end

  def environment_commands
    { stop: "solidtrace stop #{id}", environments: "solidtrace env list" }
  end

  def report_h(paths)
    report = last_report
    return nil unless report

    checks = Array(report["checks"]).map do |c|
      { name: c["name"], command: c["command"], exit_status: c["exit_status"], passed: RunView.passed?(c),
        time: c["started_at"], output_tail: c["output"].to_s }
    end
    cause = report["cause_report"].presence
    session_id = report["session_id"].presence
    text, error = report_md(session_id)
    {
      time: report["at"], outcome: report["outcome"], summary: report["summary"].presence, question: report["question"].presence,
      cause_report: cause, checks: checks,
      artifacts: Array(report["artifacts"]).map do |p|
        { path: p, url: (paths.call(:artifacts, p) if session_id), image: IMAGE_TYPES.include?(File.extname(p).downcase) }
      end,
      artifacts_note: artifacts_note(report),
      no_artifacts: report["outcome"] == "done" && checks.none? { |c| c[:passed] } &&
        !(cause && run.dig("pr", "url").blank?),
      report_md: text, report_md_error: error,
    }
  end

  def report_md(session_id)
    return [ nil, "#{SESSION_NOT_RECORDED}, so artifacts/report.md cannot show." ] unless session_id

    body, = EventStore.agent_artifacts!(project_id: project.id, session_id: session_id, path: REPORT_FILE,
      read_timeout: TIMEOUT_SECONDS)
    [ body.dup.force_encoding(Encoding::UTF_8).scrub, nil ]
  rescue EventStore::NotFound
    [ nil, "artifacts/report.md is not uploaded yet." ]
  rescue EventStore::Unavailable, EventStore::Rejected => e
    [ nil, "EventStore can't read artifacts/report.md: #{e.message}" ]
  end
end
