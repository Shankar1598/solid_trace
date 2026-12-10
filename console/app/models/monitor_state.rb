# frozen_string_literal: true

class MonitorState < ApplicationRecord
  enum :status, { ok: "ok", firing: "firing" }, prefix: true, validate: true

  belongs_to :monitor, class_name: "LogMonitor", inverse_of: :states

  validates :since, presence: true

  def group
    MonitorState.group_of(group_key)
  end

  def self.group_of(group_key)
    group_key.blank? ? {} : JSON.parse(group_key)
  end
end
