# frozen_string_literal: true

# EventStore writes the rows and keeps the bytes (ADR 0001); Console only
# reads them.
class Artifact < ApplicationRecord
  belongs_to :organization
  belongs_to :uploaded_by_user, class_name: "User", optional: true

  # The rows in upload order, the oldest first, as each page shows the
  # files of an Agent session.
  def self.list_rows
    includes(:uploaded_by_user).order(:created_at, :id).map(&:listed)
  end

  def self.of_sessions(organization, session_ids)
    organization.artifacts.where(agent_session_id: session_ids.map(&:downcase)).list_rows
  end

  def readonly?
    true
  end

  def deleted?
    deleted_at.present?
  end

  def text?
    content_type == "text/markdown" || html?
  end

  def html?
    content_type == "text/html"
  end

  def listed
    {
      id: id, caption: caption, content_type: content_type, byte_size: byte_size, agent_session_id: agent_session_id,
      uploaded_by: uploaded_by_user&.then { |user| user.name.presence || user.email }, created_at: created_at, deleted_at: deleted_at,
      chapters: chapters,
    }
  end
end
