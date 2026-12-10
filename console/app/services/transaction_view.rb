# frozen_string_literal: true

class TransactionView
  include EventStoreView

  attr_reader :project, :name, :range, :environment

  def initialize(project:, name:, range:, environment: nil)
    @project = project
    @name = name.to_s
    @range = range
    @environment = environment.presence
  end

  def to_h
    found = answer || {}
    {
      project: project_ref(project), name: name, label: TransactionsView.label(name),
      range: TransactionsView.range_h(range), environment: environment, event_store: event_store,
      summary: answer && TransactionsView.numbers(answer),
      bucket_seconds: found["bucket_seconds"],
      releases: Array(found["releases"]), ops: Array(found["ops"]), groups: Array(found["groups"]),
      repeats: Array(found["repeats"]), slowest: Array(found["slowest"]),
    }
  end

  private

  def answer
    event_store_answer("Transaction") do
      EventStore.transaction!(project_id: project.id, name: name, from: range.from, to: range.to,
        environment: environment, read_timeout: TransactionsView::TIMEOUT_SECONDS)
    end
  end
end
