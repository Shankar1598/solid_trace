# frozen_string_literal: true

class ReviewRecordView
  include EventStoreView

  TIMEOUT_SECONDS = 10
  ID = /\A\h{8}-\h{4}-\h{4}-\h{4}-\h{12}\z/

  attr_reader :organization, :key, :id

  def initialize(organization:, key: nil, id: nil)
    @organization = organization
    @key = key.presence
    @id = id.presence
  end

  def project
    organization.agent_project
  end

  def found?
    return false unless project && (key.nil? != id.nil?) && (id.nil? || ID.match?(id))

    answer
    !@not_found
  end

  def to_h
    { event_store: event_store, review_record: review_record, record: record, rounds: rounds, pr_state: pr_state }
  end

  def pr_state
    pr = review_record&.dig("pr")
    pr.present? ? PullRequestState.answer(project, pr) : nil
  end

  def review_record
    answer&.dig("review_record")
  end

  def record
    json = answer&.dig("record")
    json && JSON.parse(json)
  end

  def rounds
    Array(answer&.dig("rounds"))
  end

  private

  def answer
    event_store_answer("Review record") do
      EventStore.review_record!(project_id: project.id, key: key, id: id, read_timeout: TIMEOUT_SECONDS)
    rescue EventStore::NotFound
      @not_found = true
      nil
    end
  end
end
