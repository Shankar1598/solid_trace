# frozen_string_literal: true

class Artifact < ApplicationRecord
  belongs_to :organization
  belongs_to :uploaded_by_user, class_name: "User", optional: true
  belongs_to :deleted_by_user, class_name: "User", optional: true

  def self.list_rows
    includes(:uploaded_by_user, :deleted_by_user).order(:created_at, :id).map(&:listed)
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

  # EventStore checks the same rule for a token, and also lets a token of
  # the Run of the Artifact's Agent session change it.
  def changeable_by?(user)
    uploaded_by_user_id == user.id || organization.admin?(user)
  end

  def listed
    {
      id: id, caption: caption, content_type: content_type, byte_size: byte_size, agent_session_id: agent_session_id,
      uploaded_by: person_name(uploaded_by_user), created_at: created_at, changed_at: changed_at, deleted_at: deleted_at,
      deleted_by: person_name(deleted_by_user), chapters: chapters,
    }
  end

  private

  def person_name(user)
    user&.then { |person| person.name.presence || person.email }
  end
end
