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

  # The board is the default. A URL with a filter of the List view and no view
  # is a link from before the board, so it opens the List view.
  def self.view(params)
    view = params[:view].to_s
    return view if VIEWS.include?(view)

    view.blank? && params.values_at(:state, :range, :from, :to).any?(&:present?) ? "list" : "board"
  end

  attr_reader :user, :organization, :range, :filters, :view

  def initialize(user:, organization:, range:, filters: {}, view: "list")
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
      rows: rows, more: read.answer&.dig("more") || false, projects: organization.factory_project_choices, states: STATES,
    }
  end

  def rows
    Array(read.answer&.dig("runs")).map { |row| RunRow.of(row) }
  end

  private

  def read
    @read ||= DispatcherRead.of(user: user, organization: organization, needs: "more", limits: Dispatcher::SHORT) do |dispatcher|
      view == "board" ? active_rows(dispatcher) : dispatcher.run_rows(from: range.from, to: range.to, limit: Dispatcher::MOST_RUN_ROWS, **filters)
    end
  end

  # The board shows the Runs that are Active now, so it gives no range and no state.
  def active_rows(dispatcher)
    query = { active: 1, project: filters[:project], limit: Dispatcher::MOST_RUN_ROWS }.compact
    dispatcher.request(:get, "/api/v1/runs?#{query.to_query}")
  end
end
