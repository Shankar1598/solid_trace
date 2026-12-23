# frozen_string_literal: true

class RunsView
  DEFAULT_SPAN = "30d"
  VIEWS = %w[board list].freeze
  STATES = %w[queued running waiting_on_person waiting_on_account_limit taken_over done failed stopped].freeze

  def self.range(range: nil, from: nil, to: nil)
    range = DEFAULT_SPAN if range.blank? && from.blank? && to.blank?
    McpTools::TimeRange.parse(range: range, from: from, to: to)
  end

  def self.filters(params)
    state = params[:state].to_s
    { project: params[:project].to_s.strip.presence, state: STATES.include?(state) ? state : nil }
  end

  # A URL with a filter of the List view and no view is a link from before the
  # board, so it opens the List view.
  def self.view(params)
    view = params[:view].to_s
    return view if VIEWS.include?(view)

    view.blank? && params.values_at(:state, :range, :from, :to).any?(&:present?) ? "list" : "board"
  end

  attr_reader :user, :organization, :range, :filters, :view

  def initialize(user:, organization:, range:, view:, filters: {})
    @user = user
    @organization = organization
    @range = range
    @filters = { project: nil, state: nil }.merge(filters.compact)
    @view = view
  end

  def to_h
    return { on: false } unless organization.agent_project

    {
      on: true, view: view, range: TransactionsView.range_h(range), filters: filters, dispatcher: read.notice,
      rows: read.rows, more: read.more?, projects: organization.factory_project_choices, states: STATES,
    }
  end

  # The board has only the Active Runs. When it has none, one more read looks for
  # a finished Run, while the Organization still needs its starter Dashboard.
  def any_run?
    return false unless organization.agent_project
    return true if read.rows.any?
    return false unless view == "board" && read.ok? && organization.factory_dashboard_made_at.nil?

    span = self.class.range
    DispatcherRead.of_runs(user: user, organization: organization, from: span.from, to: span.to, limit: 1).rows.any?
  end

  private

  def read
    @read ||= DispatcherRead.of_runs(user: user, organization: organization, **query)
  end

  # The board shows the Runs that are Active now, so it gives no range and no state.
  def query
    return { active: true, project: filters[:project] } if view == "board"

    { from: range.from, to: range.to, **filters }
  end
end
