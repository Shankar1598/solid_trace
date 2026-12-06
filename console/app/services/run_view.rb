# frozen_string_literal: true

# One Run of an Organization's Agent Project as a member sees it on the Run
# page, from its run events (EventStore's GET /runs/:run_id): the Run as its
# last event shows it (the state with its reason, the trigger and actor, the
# Project, repository, folder, base branch and PR), its Executions, its
# events and interventions, the last report with its checks and Run
# artifacts (artifacts/report.md in full), its Agent sessions, the take-over
# (its VM and attach command) while the Run is taken over, and the CLI
# commands to message, take over or stop it. A dev environment has its
# attach command and start steps (RunView.environment) in place of the
# take-over, and only the commands to stop it and to list the person's dev
# environments. Made here once, so that the
# page and the MCP server's get_run cannot drift.
#
# The Attributes of each event kind are in EventStore's storage/runs.go.
class RunView
  include EventStoreView

  # How long Console waits for EventStore, in seconds.
  TIMEOUT_SECONDS = 10
  # The event kinds that are a person's (or a sender's) intervention, each
  # with its actor (story 90). An event that the Dispatcher itself makes, as
  # the switch to a free account, is not an intervention: the closing totals
  # (totals.interventions) do not count it. Nor is the take-over of an
  # interactive start.
  INTERVENTIONS = %w[message_accepted interrupt stop take_over account_switched continue].freeze
  DISPATCHER = "dispatcher"
  # The states from which a stop applies (the Run model's transitions).
  STOPPABLE = %w[queued running taken_over waiting_on_person waiting_on_account_limit].freeze
  REPORT_FILE = "artifacts/report.md"
  IMAGE_TYPES = %w[.png .jpg .jpeg .gif .webp].freeze
  # The event Attribute that names the event's detail on the page.
  DETAILS = {
    "message_accepted" => "message.text", "interrupt" => "message.text", "execution_ended" => "execution.reason",
    "report" => "report.outcome", "pr_opened" => "run.pr.url", "pr_outcome" => "run.pr.outcome",
  }.freeze

  attr_reader :organization, :id

  # The form (interactive for a take-over) and the attach command that one
  # run event of an Execution gives, with only the ones that it has: the
  # fold of RunView#executions and RunDetail#executions over the events.
  def self.execution_form(attributes)
    { form: attributes["execution.form"].presence, attach: attributes["execution.attach"].presence }.compact
  end

  # The Agent sessions that the events of a Run name, in the order of their
  # first event.
  def self.agent_session_ids(events)
    events.filter_map { |log| log.dig("attributes", "agent.session_id").presence }.uniq
  end

  # The steps of a dev environment's start that a run event of the
  # Dispatcher ends, by the event's kind: queued, then VM ready (its
  # Execution started on its VM).
  EVENT_STEPS = { "queued" => "queued", "execution_started" => "VM ready" }.freeze
  # The steps that the wrapper's start_step events end (step.name), by
  # their constant in cli/dispatcherapi. A test reads the Go constants and
  # fails when they are not these.
  WRAPPER_STEPS = { "StepCloned" => "cloned", "StepSetup" => "setup returned", "StepReady" => "shell ready" }.freeze
  # The step that ends when the shell of a dev environment is ready.
  SHELL_READY = WRAPPER_STEPS.fetch("StepReady")
  # Each step of a dev environment's start, in order.
  START_STEPS = [ *EVENT_STEPS.values, *WRAPPER_STEPS.values ].freeze
  START_STEP = "start_step"

  # What a dev environment adds to its Run, from its run events, as the
  # Run page and get_run give it; nil for a task Run. attach is the
  # command that attaches a person to its shell, while its Execution is
  # live. ready is true when that shell is ready. start_steps are the
  # steps of its start (RunView.start_steps). disks are the kept disks of
  # its VMs (RunView.kept_disks). run is a Run as EventStore gives it
  # (run_kind, state, closed).
  def self.environment(run, events)
    return nil unless RunKind.of(run) == RunKind::ENVIRONMENT

    # A dev environment has one Execution, and is stopped when it ends.
    live = run["state"] == "taken_over" ? live_execution(run, events) : nil
    { attach: live&.dig(:attach), ready: !!live && shell_ready?(events, live[:id]), start_steps: start_steps(events),
      disks: kept_disks(events) }
  end

  DISK_KEPT = "disk_kept"
  DISK_DELETED = "disk_deleted"

  # The disk of each VM of a dev environment that the delete of the VM
  # kept, in order: its name, the time when the Dispatcher deletes it
  # (deletes_at), and the time when it did (deleted_at, nil while the disk
  # is kept). The next dev environment of the same person and branch
  # mounts the newest such disk at ~/previous.
  def self.kept_disks(events)
    disks = {}
    events.each do |log|
      a = log["attributes"] || {}
      name = a["disk.name"].presence
      next unless name

      case a["event.kind"]
      when DISK_KEPT
        disks[name] ||= { name: name, deletes_at: a["disk.deletes_at"], deleted_at: nil }
      when DISK_DELETED
        (disks[name] ||= { name: name, deletes_at: nil, deleted_at: nil })[:deleted_at] = log["time"]
      end
    end
    disks.values
  end

  # The steps of a dev environment's start (START_STEPS) that ended, in
  # order, each with the time that it first ended and its seconds from the
  # step before (nil for the first).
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

  # True when the wrapper said that the shell of the Execution is ready. A
  # step of another Execution does not count.
  def self.shell_ready?(events, execution_id)
    events.any? do |log|
      a = log["attributes"] || {}
      a["event.kind"] == START_STEP && a["step.name"] == SHELL_READY && a["execution.id"] == execution_id
    end
  end

  # The live Execution of the Run (RunView.executions), nil when no
  # Execution is live.
  def self.live_execution(run, events)
    executions(run, events).find { |e| e[:live] }
  end

  # Each Execution of the Run, from its execution_started and
  # execution_ended events: its start, end, reason, exit code, account, VM,
  # form (headless, or interactive for a take-over, with its attach
  # command) and duration. An Execution that has not ended has no end and
  # no duration. live is true when it started, has not ended, its machine
  # is not lost, and the Run is not closed.
  def self.executions(run, events)
    by_id = {}
    events.each do |log|
      a = log["attributes"] || {}
      kind = a["event.kind"]
      next unless %w[execution_started execution_ended machine_lost].include?(kind) && a["execution.id"].present?

      e = by_id[a["execution.id"]] ||= { id: a["execution.id"], start: nil, end: nil, reason: nil, exit_code: nil,
                                         account: nil, vm: nil, form: "headless", attach: nil, duration_seconds: nil,
                                         lost: false }
      e[:account] = a["execution.account"].presence || e[:account]
      e[:vm] = a["execution.vm"].presence || e[:vm]
      e.merge!(execution_form(a))
      if kind == "machine_lost"
        # The machine went with no notice: the Execution has no end event.
        e[:lost] = true
        e[:reason] ||= a["machine_lost.reason"].presence
      elsif kind == "execution_started"
        e[:start] = log["time"]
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

  def initialize(organization:, id:)
    @organization = organization
    @id = id
  end

  def project
    organization.agent_project
  end

  # False when the Organization has no Agent Project, or EventStore has no
  # event of the Run.
  def found?
    return false unless project

    answer
    !@not_found
  end

  # The page's props; paths is a block that gives the paths of the page's
  # links: paths.call(:agent_session, session_id) and
  # paths.call(:artifacts, path).
  def to_h(&paths)
    environment = RunView.environment(run, raw_events)
    {
      event_store: event_store, run: run, project: run_project, executions: executions, events: events,
      interventions: events.select { |e| e[:intervention] }, report: report_h(paths),
      agent_sessions: RunView.agent_session_ids(raw_events).map { |s| { id: s, path: paths.call(:agent_session, s) } },
      take_over: environment ? nil : take_over, environment: environment,
      commands: environment ? environment_commands : commands,
    }
  end

  # The Run as its last event shows it, as a row of the Runs list. When
  # EventStore cannot read the Run, an empty row with the Run's id, so that
  # the page can show its header and the EventStore error.
  def run
    answer&.dig("run") || empty_run
  end

  def stoppable?
    !run["closed"] && STOPPABLE.include?(run["state"])
  end

  # Each event in run.seq order: its kind, time, state, actor, whether it is
  # an intervention, and its detail (the message, the end reason, the
  # report's outcome, the PR).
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

  # While the Run is taken over, the take-over from its last take_over
  # event: the VM, the command that attaches to the terminal there, and the
  # person who took over. Else nil. A take-over of a Run with no live
  # Execution queues the Run, and its event has no VM: the VM and the
  # attach command are then the take-over Execution's, while it is live.
  def take_over
    return nil unless run["state"] == "taken_over"

    a = raw_events.reverse.find { |log| log.dig("attributes", "event.kind") == "take_over" }&.dig("attributes")
    return nil unless a

    place = { vm: a["execution.vm"].presence, attach: a["execution.attach"].presence }
    place = RunView.live_execution(run, raw_events) || {} unless place[:vm]
    { vm: place[:vm], attach: place[:attach], by: actor(a) }
  end

  # Each Execution (RunView.executions).
  def executions
    RunView.executions(run, raw_events)
  end

  # The last report event, nil when the Run has none.
  def last_report
    @last_report ||= raw_events.reverse.find { |log| log.dig("attributes", "event.kind") == "report" }&.dig("attributes")
  end

  # The Agent session that holds path, an Artifact that a report of
  # the Run names, or nil when no report names it.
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

  # The detail of an event: the Attribute that DETAILS names, or for a
  # switch of account, "<old> to <new>".
  def detail(kind, attributes)
    return "#{attributes['account.old']} to #{attributes['account.new']}" if kind == "account_switched" && attributes["account.new"].present?

    DETAILS[kind] && attributes[DETAILS[kind]].presence
  end

  # The take-over of an interactive start is how the Run starts, not an
  # intervention, as in the closing totals. EventStore gives
  # run.started_interactive as a JSON true.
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

  # A dev environment takes no message, take-over or hand-back.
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
      # A cause report removes the flag only when the Run has no PR: a PR
      # with no check that passed keeps "no artifacts".
      no_artifacts: a["report.outcome"] == "done" && checks.none? { |c| c[:passed] } &&
        !(cause && run.dig("pr", "url").blank?),
      report_md: text, report_md_error: error,
    }
  end

  # artifacts/report.md of the report's Agent session, in full: [text, nil],
  # or [nil, why it cannot show].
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
