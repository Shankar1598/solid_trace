# frozen_string_literal: true

class TransactionsView
  include EventStoreView

  TIMEOUT_SECONDS = 10
  DEFAULT_SPAN = "24h"
  UNPARAMETERISED = "<unparameterised>"
  NUMBERS = %w[throughput_per_minute p50_us p95_us p99_us error_rate time_consumed_us].freeze

  def self.range(range: nil, from: nil, to: nil)
    range = DEFAULT_SPAN if range.blank? && from.blank? && to.blank?
    McpTools::TimeRange.parse(range: range, from: from, to: to)
  end

  def self.label(name)
    name == UNPARAMETERISED ? "Unparameterised" : name
  end

  def self.numbers(answer)
    answer.slice("sampled", "p50_us", "p95_us", "p99_us", "error_rate", "time_consumed_us")
      .merge("throughput_per_minute" => answer["throughput"].to_f * 60)
  end

  def self.range_h(range)
    { span: range.span, from: range.from.utc.iso8601(3), to: range.to.utc.iso8601(3) }
  end

  attr_reader :project, :range, :environment

  def initialize(project:, range:, environment: nil)
    @project = project
    @range = range
    @environment = environment.presence
  end

  def to_h
    {
      project: project_ref(project), range: self.class.range_h(range), environment: environment,
      event_store: event_store, environments: Array(answer&.dig("environments")), transactions: transactions,
    }
  end

  def transactions
    Array(answer&.dig("transactions")).map do |t|
      current = self.class.numbers(t)
      previous = t["previous"] && self.class.numbers(t["previous"])
      { name: t["name"], label: self.class.label(t["name"]), **current.symbolize_keys, previous: previous, change: change(current, previous) }
    end
  end

  private

  def change(current, previous)
    return nil unless previous

    NUMBERS.to_h do |number|
      now, before = current[number].to_f, previous[number].to_f
      [ number, number == "error_rate" ? now - before : (before.zero? ? nil : (now - before) / before) ]
    end
  end

  def answer
    event_store_answer("Transactions") do
      EventStore.transactions!(project_id: project.id, from: range.from, to: range.to, environment: environment,
        read_timeout: TIMEOUT_SECONDS)
    end
  end
end
