# frozen_string_literal: true

class RunView
  include EventStoreView

  TIMEOUT_SECONDS = 10
  INTERVENTIONS = %w[message_accepted interrupt stop take_over account_switched continue].freeze
  DISPATCHER = "dispatcher"
  STOPPABLE = %w[queued running taken_over waiting_on_person waiting_on_account_limit].freeze
  REPORT_FILE = "artifacts/report.md"
  IMAGE_TYPES = %w[.png .jpg .jpeg .gif .webp].freeze
  DETAILS = {
    "message_accepted" => "message.text", "interrupt" => "message.text", "execution_ended" => "execution.reason",
    "report" => "report.outcome", "pr_opened" => "run.pr.url", "pr_outcome" => "run.pr.outcome",
    "logs_not_sent" => "logs.reason",
  }.freeze
  CHECK_KEYS = %w[name command exit_status passed started_at head_commit clean].freeze
  # The Run Logs' times come from the agent VM's clock, and the last ones
  # arrive after the end of their Execution.
  LOGS_MARGIN = 1.minute

  attr_reader :organization, :id

  VM_COMMANDS = { attach: "execution.attach", shell: "execution.shell", root_shell: "execution.root_shell",
                  herdr_via: "execution.herdr_via" }.freeze

  def self.execution_form(attributes)
    { form: attributes["execution.form"].presence, **VM_COMMANDS.transform_values { |name| attributes[name].presence } }.compact
  end

  def self.choice(events)
    { "model" => latest(events, "run.model").to_s, "effort" => latest(events, "run.effort").to_s }
  end

  def self.latest(events, name)
    events.reverse_each.map { |log| log["attributes"].is_a?(Hash) ? log["attributes"][name] : nil }.find(&:present?)
  end

  def self.agent_session_ids(events)
    events.filter_map { |log| log.dig("attributes", "agent.session_id").presence }.uniq
  end

  EVENT_STEPS = { "queued" => "queued", "execution_started" => "VM ready" }.freeze
  WRAPPER_STEPS = { "StepCloned" => "cloned", "StepSetup" => "setup returned", "StepReady" => "shell ready" }.freeze
  SHELL_READY = WRAPPER_STEPS.fetch("StepReady")
  START_STEPS = [ *EVENT_STEPS.values, *WRAPPER_STEPS.values ].freeze
  START_STEP = "start_step"

  def self.environment(run, events)
    return nil unless run["run_kind"] == RunKind::ENVIRONMENT

    live = run["state"] == "taken_over" ? live_execution(run, events) : nil
    { **VM_COMMANDS.keys.index_with { |name| live&.dig(name) }, ready: !!live && shell_ready?(events, live[:id]),
      start_steps: start_steps(events) }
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

  # The board of a Run, from the Dispatcher's read of it: the Run stage, each Build ticket with its last check and
  # its changes that were not applied, the changes of the Run stage and of a ticket that does not exist, and the
  # would-refuse rows. The page and get_run give it as it is.
  def self.board(dispatcher_run)
    changes = Array(dispatcher_run["not_applied"]).map { |c| board_change(c) }
    tickets = Array(dispatcher_run["tickets"])
    ids = tickets.map { |t| t["id"] }
    {
      active: dispatcher_run["active"] == true, stage: dispatcher_run["stage"].to_s, head_commit: dispatcher_run["head_commit"].to_s,
      tickets: tickets.map { |t| board_ticket(t, changes.select { |c| c[:ticket] == t["id"] }) },
      not_applied: changes.reject { |c| ids.include?(c[:ticket]) },
      would_refuse: Array(dispatcher_run["would_refuse"]).map { |r| board_refusal(r) },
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
      no_check_passed: row["no_check_passed"] == true, refuses: row["refuses"] == true, at: row["at"] }
  end

  def self.start_steps(events)
    times = {}
    events.each do |log|
      a = log["attributes"] || {}
      name = a["event.kind"] == START_STEP ? a["step.name"].presence : EVENT_STEPS[a["event.kind"]]
      times[name] ||= log["time"] if name
    end
    before = nil
    times.map do |name, time|
      at = Time.iso8601(time)
      seconds = before && (at - before).round
      before = at
      { name: name, time: time, seconds: seconds }
    end
  end

  def self.shell_ready?(events, execution_id)
    events.any? do |log|
      a = log["attributes"] || {}
      a["event.kind"] == START_STEP && a["step.name"] == SHELL_READY && a["execution.id"] == execution_id
    end
  end

  def self.live_execution(run, events)
    executions(run, events).find { |e| e[:live] }
  end

  def self.executions(run, events)
    by_id = {}
    events.each do |log|
      a = log["attributes"] || {}
      kind = a["event.kind"]
      next unless %w[execution_started execution_ended machine_lost].include?(kind) && a["execution.id"].present?

      e = by_id[a["execution.id"]] ||= { id: a["execution.id"], start: nil, end: nil, reason: nil, exit_code: nil,
                                         account: nil, vm: nil, form: "headless", attach: nil, duration_seconds: nil,
                                         lost: false, logs_project: nil }
      e[:account] = a["execution.account"].presence || e[:account]
      e[:vm] = a["execution.vm"].presence || e[:vm]
      e.merge!(execution_form(a))
      if kind == "machine_lost"
        e[:lost] = true
        e[:reason] ||= a["machine_lost.reason"].presence
      elsif kind == "execution_started"
        e[:start] = log["time"]
        e[:logs_project] = a["logs.project"].presence
      else
        e[:end] = log["time"]
        e[:reason] = a["execution.reason"].presence
        e[:exit_code] = a["execution.exit_code"]&.to_i
      end
    end
    by_id.values.each do |e|
      e[:duration_seconds] = (Time.iso8601(e[:end]) - Time.iso8601(e[:start])).round if e[:start] && e[:end]
      e[:live] = !!e[:start] && e[:end].nil? && !e[:lost] && !run["closed"]
    end
  end

  # The Project, the Query and the range that read the Run Logs. The range
  # covers each Execution of the Run that had [logs], and the Project is the
  # newest one's. nil: no Execution had [logs].
  def self.logs(run, events)
    had = executions(run, events).select { |e| e[:start] && e[:logs_project] }
    return nil if had.empty?

    to = had.any? { |e| e[:live] } ? Time.current : had.map { |e| Time.iso8601(e[:end] || events.last["time"]) }.max
    { project: had.last[:logs_project], query: "where run_id == \"#{run['id']}\"",
      from: (Time.iso8601(had.first[:start]) - LOGS_MARGIN).utc.iso8601(3), to: (to + LOGS_MARGIN).utc.iso8601(3) }
  end

  def initialize(organization:, id:)
    @organization = organization
    @id = id
  end

  def project
    organization.agent_project
  end

  def found?
    return false unless project

    answer
    !@not_found
  end

  def to_h(&paths)
    environment = RunView.environment(run, raw_events)
    {
      event_store: event_store, run: run, project: run_project, executions: executions, events: events,
      interventions: events.select { |e| e[:intervention] }, report: report_h(paths),
      agent_sessions: RunView.agent_session_ids(raw_events).map { |s| { id: s, path: paths.call(:agent_session, s) } },
      take_over: environment ? nil : take_over, environment: environment, logs: logs_link,
      commands: environment ? environment_commands : commands,
    }
  end

  def run
    @run ||= (answer&.dig("run") || empty_run).merge(RunView.choice(raw_events))
  end

  def stoppable?
    !run["closed"] && STOPPABLE.include?(run["state"])
  end

  def events
    @events ||= raw_events.map do |log|
      a = log["attributes"] || {}
      kind = a["event.kind"].to_s
      {
        seq: a["run.seq"]&.to_i, time: log["time"], kind: kind, state: a["run.state"], reason: a["run.reason"].presence,
        actor: actor(a), intervention: intervention?(kind, a), detail: detail(kind, a),
      }
    end
  end

  def take_over
    return nil unless run["state"] == "taken_over"

    a = raw_events.reverse.find { |log| log.dig("attributes", "event.kind") == "take_over" }&.dig("attributes")
    return nil unless a

    place = { vm: a["execution.vm"].presence, attach: a["execution.attach"].presence }
    place = RunView.live_execution(run, raw_events) || {} unless place[:vm]
    { vm: place[:vm], attach: place[:attach], by: actor(a) }
  end

  def executions
    RunView.executions(run, raw_events)
  end

  def last_report
    @last_report ||= raw_events.reverse.find { |log| log.dig("attributes", "event.kind") == "report" }&.dig("attributes")
  end

  def artifact_session(path)
    raw_events.reverse_each do |log|
      a = log["attributes"] || {}
      next unless a["event.kind"] == "report" && a["agent.session_id"].present?
      return a["agent.session_id"] if path == REPORT_FILE || Array(a["report.artifacts"]).include?(path)
    end
    nil
  end

  private

  def raw_events
    Array(answer&.dig("events"))
  end

  def detail(kind, attributes)
    return "#{attributes['account.old']} to #{attributes['account.new']}" if kind == "account_switched" && attributes["account.new"].present?
    return logs_stopped(attributes) if kind == "logs_stopped"
    return plugins(attributes) if kind == "plugins"
    return harness_loaded(attributes) if kind == "harness_loaded"

    DETAILS[kind] && attributes[DETAILS[kind]].presence
  end

  def plugins(attributes)
    loaded, failed = attributes.values_at("plugins.loaded", "plugins.failed").map(&:presence)
    [ loaded && "loaded #{loaded}", failed && "failed #{failed}" ].compact.join("; ").presence
  end

  def harness_loaded(attributes)
    model, effort, plugins, skills, agents =
      attributes.values_at("harness.model", "harness.effort", "harness.plugins", "harness.skills", "harness.agents").map(&:presence)
    [ "model #{model || 'unknown'}, effort #{effort || 'not given by the factory'}", plugins && "plugins #{plugins}",
      skills && "skills #{skills}", agents && "agents #{agents}" ].compact.join("; ")
  end

  def logs_stopped(attributes)
    seconds = attributes["logs.drain_seconds"]
    [ seconds && "Vector stopped after #{seconds.to_f.round(1)} s", attributes["logs.reason"].presence ].compact.join(": ").presence
  end

  def logs_link
    logs = RunView.logs(run, raw_events)
    return nil unless logs

    project = organization.projects.find_by(slug: logs[:project])
    path = project && Rails.application.routes.url_helpers.project_logs_path(project, org_slug: organization.slug,
      from: logs[:from], to: logs[:to], mode: "query", q: logs[:query])
    { project: logs[:project], path: path }
  end

  def intervention?(kind, attributes)
    INTERVENTIONS.include?(kind) && attributes["actor.kind"] != DISPATCHER && attributes["run.started_interactive"] != true
  end

  def actor(attributes)
    { kind: attributes["actor.kind"].to_s, id: attributes["actor.id"].to_s, name: attributes["actor.name"].to_s }
  end

  def run_project
    slug = run["project"].presence
    found = slug && organization.projects.find_by(slug: slug)
    found ? { name: found.name, slug: found.slug } : nil
  end

  def empty_run
    {
      "id" => id, "seq" => 0, "time" => nil, "kind" => "", "run_kind" => "", "state" => "", "reason" => "", "project" => "",
      "repository" => "", "folder" => "", "base_branch" => "", "trigger" => "", "title" => "",
      "actor" => { "kind" => "", "id" => "", "name" => "" }, "pr" => { "url" => "", "outcome" => "" },
      "executions" => 0, "active" => false, "closed" => false,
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
    a = last_report
    return nil unless a

    checks = Array(a["report.checks"]).map do |c|
      { name: c["name"], command: c["command"], exit_status: c["exit_status"]&.to_i, passed: c["exit_status"].to_i.zero? && !c["exit_status"].nil?,
        time: c["time"], output_tail: c["output_tail"].to_s }
    end
    cause = a["report.cause_report"].presence
    text, error = report_md(a["agent.session_id"].presence)
    {
      outcome: a["report.outcome"], summary: a["report.summary"].presence, question: a["report.question"].presence,
      cause_report: cause, checks: checks,
      artifacts: Array(a["report.artifacts"]).map do |p|
        { path: p, url: paths.call(:artifacts, p), image: IMAGE_TYPES.include?(File.extname(p).downcase) }
      end,
      no_artifacts: a["report.outcome"] == "done" && checks.none? { |c| c[:passed] } &&
        !(cause && run.dig("pr", "url").blank?),
      report_md: text, report_md_error: error,
    }
  end

  def report_md(session_id)
    return [ nil, "The report names no Agent session, so artifacts/report.md cannot show." ] unless session_id

    body, = EventStore.agent_artifacts!(project_id: project.id, session_id: session_id, path: REPORT_FILE,
      read_timeout: TIMEOUT_SECONDS)
    [ body.dup.force_encoding(Encoding::UTF_8).scrub, nil ]
  rescue EventStore::NotFound
    [ nil, "artifacts/report.md is not uploaded yet." ]
  rescue EventStore::Unavailable, EventStore::Rejected => e
    [ nil, "EventStore can't read artifacts/report.md: #{e.message}" ]
  end

  def answer
    event_store_answer("Run") do
      EventStore.run!(project_id: project.id, run_id: id).tap { |found| @not_found = true if found.nil? }
    end
  end
end
