# frozen_string_literal: true

module EventStoreView
  def event_store
    answer
    @unavailable ? { available: false, error: @unavailable } : { available: true }
  end

  private

  def event_store_answer(what)
    return @answer if defined?(@answer)

    @answer = yield
  rescue EventStore::Unavailable, EventStore::Rejected => e
    Rails.logger.error("#{what.upcase_first}: #{e.message}")
    @unavailable = "EventStore can't read the #{what}: #{e.message}"
    @answer = nil
  end

  def project_ref(project)
    { id: project.id, name: project.name, slug: project.slug }
  end
end
