# frozen_string_literal: true

class RunsView
  include EventStoreView

  TIMEOUT_SECONDS = 10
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

  attr_reader :organization, :range, :filters

  def initialize(organization:, range:, filters: {})
    @organization = organization
    @range = range
    @filters = { project: nil, state: nil }.merge(filters.compact)
  end

  def project
    organization.agent_project
  end

  def to_h
    return { on: false } unless project

    {
      on: true, range: TransactionsView.range_h(range), filters: filters, event_store: event_store,
      rows: rows, more: answer&.dig("more") || false, projects: organization.factory_project_choices, states: STATES,
    }
  end

  def rows
    Array(answer&.dig("runs"))
  end

  private

  def answer
    event_store_answer("Runs") do
      EventStore.runs!(project_id: project.id, from: range.from, to: range.to, project: filters[:project],
        state: filters[:state], read_timeout: TIMEOUT_SECONDS)
    end
  end
end
