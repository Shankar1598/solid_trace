# frozen_string_literal: true

class AgentSessionView
  include EventStoreView

  TIMEOUT_SECONDS = 10
  RESUME_FLAGS = %w[cut partial].freeze
  RESUME_WARNING = "The record of this Agent session is cut or partial, so a resume of this Agent session can fail."
  ORDERS = %w[oldest newest].freeze
  STEP_KINDS = { "person" => "person", "assistant" => "agent", "tool" => "tool",
                 "not from a person" => "not from a person", "system" => "system" }.freeze

  attr_reader :organization, :id, :path, :cursor, :place, :search, :limit, :order

  def initialize(organization:, id:, path: nil, cursor: nil, place: nil, search: nil, limit: nil, order: nil)
    @organization = organization
    @id = id
    @path = path.presence
    @cursor = cursor.presence
    @place = place.presence
    @search = search.to_s.strip.presence
    @limit = limit
    @order = ORDERS.include?(order.to_s) ? order.to_s : nil
  end

  def project
    organization.agent_project
  end

  def found?
    return false unless project

    answer
    !@not_found
  end

  def to_h
    {
      event_store: event_store, agent_session: header&.except("task_list"), subagents: Array(answer&.dig("subagents")),
      cost_label: AgentSessionsView::COST_LABEL, resume_warning: resume_warning,
    }.merge(timeline_h)
  end

  def timeline_h
    { steps: steps, next_cursor: answer&.dig("next_cursor").presence }
  end

  def session
    answer&.dig("agent_session")
  end

  def header
    return @header if defined?(@header)

    @header = session && AgentSessionsView.named_rows([ session ]).first
  end

  def resume_warning
    RESUME_WARNING if (Array(header&.dig("flags")) & RESUME_FLAGS).any?
  end

  def raw_line(path:, version:, offset:)
    return nil unless project

    EventStore.agent_session_line!(project_id: project.id, id: id, path: path, version: version, offset: offset,
      read_timeout: TIMEOUT_SECONDS)
  rescue EventStore::NotFound
    nil
  end

  def steps
    Array(answer&.dig("steps")).map { |step| step.merge("from" => author(step["role"])) }
  end

  def place_found?
    place.nil? || steps.first&.dig("place") == place
  end

  private

  def author(role)
    kind = STEP_KINDS.fetch(role.to_s, role.to_s)
    return { kind: kind } unless kind == "person"

    own = header && header["run"].nil?
    { kind: kind, name: own ? header.dig("person", :name) : nil }
  end

  def answer
    event_store_answer("Agent session") do
      EventStore.agent_session!(project_id: project.id, id: id, path: path, cursor: cursor, from: place, search: search, limit: limit,
        order: order, read_timeout: TIMEOUT_SECONDS)
    rescue EventStore::NotFound
      @not_found = true
      nil
    rescue EventStore::Rejected
      raise unless place
      nil
    end
  end
end
