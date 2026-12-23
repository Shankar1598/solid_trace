# frozen_string_literal: true

class RunsView
  DEFAULT_SPAN = "30d"
  STATES = %w[queued running waiting_on_person waiting_on_account_limit taken_over done failed stopped].freeze

  def self.range(range: nil, from: nil, to: nil)
    range = DEFAULT_SPAN if range.blank? && from.blank? && to.blank?
    McpTools::TimeRange.parse(range: range, from: from, to: to)
  end

  def self.filters(params)
    state = params[:state].to_s
    { project: params[:project].to_s.strip.presence, state: STATES.include?(state) ? state : nil }
  end

  attr_reader :user, :organization, :range, :filters

  def initialize(user:, organization:, range:, filters: {})
    @user = user
    @organization = organization
    @range = range
    @filters = { project: nil, state: nil }.merge(filters.compact)
  end

  def to_h
    return { on: false } unless organization.agent_project

    {
      on: true, range: TransactionsView.range_h(range), filters: filters, dispatcher: read.notice,
      rows: rows, more: read.answer&.dig("more") || false, projects: organization.factory_project_choices, states: STATES,
    }
  end

  def rows
    Array(read.answer&.dig("runs")).map { |row| RunRow.of(row) }
  end

  private

  def read
    @read ||= DispatcherRead.of(user: user, organization: organization, needs: "more", limits: Dispatcher::SHORT) do |dispatcher|
      dispatcher.run_rows(from: range.from, to: range.to, limit: Dispatcher::MOST_RUN_ROWS, **filters)
    end
  end
end
