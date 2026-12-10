# frozen_string_literal: true

class AgentSessionsView
  include EventStoreView

  TIMEOUT_SECONDS = 10
  DEFAULT_SPAN = "7d"
  RUN_FILTERS = %w[run none].freeze
  SORTS = %w[last start tokens cost].freeze
  DIRECTIONS = %w[desc asc].freeze
  COST_LABEL = "estimate at list prices"

  def self.range(range: nil, from: nil, to: nil)
    range = DEFAULT_SPAN if range.blank? && from.blank? && to.blank?
    McpTools::TimeRange.parse(range: range, from: from, to: to)
  end

  def self.filters(params)
    person = params[:person].to_s
    run = params[:run].to_s
    {
      person: person.match?(/\A[1-9]\d{0,17}\z/) ? person.to_i : nil,
      repository: params[:repository].to_s.strip.presence,
      project: params[:project].to_s.strip.presence,
      run: RUN_FILTERS.include?(run) ? run : nil,
    }
  end

  def self.order(params)
    sort = params[:sort].to_s
    direction = params[:direction].to_s
    { sort: SORTS.include?(sort) ? sort : nil, direction: DIRECTIONS.include?(direction) ? direction : nil }
  end

  attr_reader :organization, :range, :filters, :order, :limit

  def initialize(organization:, range:, filters: {}, order: {}, limit: nil)
    @organization = organization
    @range = range
    @filters = { person: nil, repository: nil, project: nil, run: nil }.merge(filters.compact)
    @order = { sort: nil, direction: nil }.merge(order.compact)
    @limit = limit
  end

  def project
    organization.agent_project
  end

  def to_h
    return { on: false } unless project

    {
      on: true, range: TransactionsView.range_h(range), filters: filters, order: order, event_store: event_store,
      rows: rows.map { |row| row.except("current_step", "task_list") }, totals: totals, more: more, cost_label: COST_LABEL,
      people: people, projects: projects, repositories: repositories,
    }
  end

  def rows
    self.class.named_rows(Array(answer&.dig("agent_sessions")))
  end

  def self.named_rows(sessions)
    names = User.where(id: sessions.map { |s| s["user_id"] }.uniq).pluck(:id, :name, :email).to_h { |id, name, email| [ id, name.presence || email ] }
    sessions.map do |s|
      run = s["run_id"].presence && { id: s["run_id"], project: s["project"].presence }
      person = s["user_id"].to_i.positive? ? { id: s["user_id"], name: names[s["user_id"]] || "User #{s['user_id']}" } : nil
      s.except("user_id", "run_id", "project", "task_list_version").merge("title" => s["title"].to_s, "person" => person, "run" => run)
    end
  end

  def totals
    zero = { "agent_sessions" => 0, "input_tokens" => 0, "output_tokens" => 0, "cache_read_tokens" => 0,
             "cache_write_tokens" => 0, "cost_usd" => nil, "no_cost" => 0 }
    zero.merge(answer&.dig("totals")&.slice(*zero.keys) || {})
  end

  def more
    answer&.dig("more") || false
  end

  def people
    organization.users.order(:name).map { |user| { id: user.id, name: user.name.presence || user.email } }
  end

  def projects
    slugs = (Array(answer&.dig("projects")) + [ filters[:project] ].compact).uniq
    organization.projects.where(agent: false, slug: slugs).order(:name).map { |p| { name: p.name, slug: p.slug } }
  end

  def repositories
    (Array(answer&.dig("repositories")) + [ filters[:repository] ].compact).uniq.sort
  end

  private

  def answer
    event_store_answer("Agent sessions") do
      EventStore.agent_sessions!(project_id: project.id, from: range.from, to: range.to, user_id: filters[:person],
        repository: filters[:repository], project: filters[:project], run: filters[:run],
        sort: order[:sort], direction: order[:direction], limit: limit,
        read_timeout: TIMEOUT_SECONDS)
    end
  end
end
