# frozen_string_literal: true

class RunView
  include EventStoreView

  TIMEOUT_SECONDS = 10
  INTERVENTIONS = %w[message_accepted interrupt stop take_over account_switched continue].freeze
  DISPATCHER = "dispatcher"
  STOPPABLE = %w[queued running taken_over waiting_on_person waiting_on_account_limit].freeze
  REPORT_FILE = "evidence/report.md"
  IMAGE_TYPES = %w[.png .jpg .jpeg .gif .webp].freeze
  DETAILS = {
    "message_accepted" => "message.text", "interrupt" => "message.text", "execution_ended" => "execution.reason",
    "report" => "report.outcome", "pr_opened" => "run.pr.url", "pr_outcome" => "run.pr.outcome",
  }.freeze

  attr_reader :organization, :id

  def self.execution_form(attributes)
    { form: attributes["execution.form"].presence, attach: attributes["execution.attach"].presence }.compact
  end

  def self.agent_session_ids(events)
    events.filter_map { |log| log.dig("attributes", "agent.session_id").presence }.uniq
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
    {
      event_store: event_store, run: run, project: run_project, executions: executions, events: events,
      interventions: events.select { |e| e[:intervention] }, report: report_h(paths),
      agent_sessions: RunView.agent_session_ids(raw_events).map { |s| { id: s, path: paths.call(:agent_session, s) } },
      take_over: take_over, commands: commands,
    }
  end

  def run
    answer&.dig("run") || empty_run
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

    i = raw_events.rindex { |log| log.dig("attributes", "event.kind") == "take_over" }
    return nil unless i

    a = raw_events[i]["attributes"]
    place = a
    if a["execution.vm"].blank?
      place = raw_events.drop(i + 1).map { |log| log["attributes"] || {} }.find do |s|
        s["event.kind"] == "execution_started" && s["execution.form"] == "interactive"
      end || {}
    end
    { vm: place["execution.vm"].presence, attach: place["execution.attach"].presence, by: actor(a) }
  end

  def executions
    by_id = {}
    raw_events.each do |log|
      a = log["attributes"] || {}
      kind = a["event.kind"]
      next unless %w[execution_started execution_ended machine_lost].include?(kind) && a["execution.id"].present?

      e = by_id[a["execution.id"]] ||= { id: a["execution.id"], start: nil, end: nil, reason: nil, exit_code: nil,
                                         account: nil, vm: nil, form: "headless", attach: nil, duration_seconds: nil,
                                         lost: false }
      e[:account] = a["execution.account"].presence || e[:account]
      e[:vm] = a["execution.vm"].presence || e[:vm]
      e.merge!(RunView.execution_form(a))
      if kind == "machine_lost"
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

  def last_report
    @last_report ||= raw_events.reverse.find { |log| log.dig("attributes", "event.kind") == "report" }&.dig("attributes")
  end

  def evidence_session(path)
    raw_events.reverse_each do |log|
      a = log["attributes"] || {}
      next unless a["event.kind"] == "report" && a["agent.session_id"].present?
      return a["agent.session_id"] if path == REPORT_FILE || Array(a["report.evidence"]).include?(path)
    end
    nil
  end

  private

  def raw_events
    Array(answer&.dig("events"))
  end

  def detail(kind, attributes)
    return "#{attributes['account.old']} to #{attributes['account.new']}" if kind == "account_switched" && attributes["account.new"].present?

    DETAILS[kind] && attributes[DETAILS[kind]].presence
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
      "id" => id, "seq" => 0, "time" => nil, "kind" => "", "state" => "", "reason" => "", "project" => "",
      "repository" => "", "folder" => "", "base_branch" => "", "trigger" => "", "title" => "",
      "actor" => { "kind" => "", "id" => "", "name" => "" }, "pr" => { "url" => "", "outcome" => "" },
      "executions" => 0, "active" => false, "closed" => false,
    }
  end

  def commands
    { message: "solidtrace message #{id} \"<your message>\"", take_over: "solidtrace take-over #{id}",
      hand_back: "solidtrace hand-back #{id} \"<your message>\"", stop: "solidtrace stop #{id}" }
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
      evidence: Array(a["report.evidence"]).map do |p|
        { path: p, url: paths.call(:evidence, p), image: IMAGE_TYPES.include?(File.extname(p).downcase) }
      end,
      no_evidence: a["report.outcome"] == "done" && checks.none? { |c| c[:passed] } &&
        !(cause && run.dig("pr", "url").blank?),
      report_md: text, report_md_error: error,
    }
  end

  def report_md(session_id)
    return [ nil, "The report names no Agent session, so evidence/report.md cannot show." ] unless session_id

    body, = EventStore.agent_evidence!(project_id: project.id, session_id: session_id, path: REPORT_FILE,
      read_timeout: TIMEOUT_SECONDS)
    [ body.dup.force_encoding(Encoding::UTF_8).scrub, nil ]
  rescue EventStore::NotFound
    [ nil, "evidence/report.md is not uploaded yet." ]
  rescue EventStore::Unavailable, EventStore::Rejected => e
    [ nil, "EventStore can't read evidence/report.md: #{e.message}" ]
  end

  def answer
    event_store_answer("Run") do
      EventStore.run!(project_id: project.id, run_id: id).tap { |found| @not_found = true if found.nil? }
    end
  end
end
