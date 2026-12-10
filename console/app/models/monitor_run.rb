# frozen_string_literal: true

class MonitorRun < ApplicationRecord
  KEEP = 100

  enum :status, { ok: "ok", error: "error", held: "held" }, prefix: true, validate: true

  belongs_to :monitor, class_name: "LogMonitor", inverse_of: :runs

  validates :ran_at, presence: true

  def found
    if monitor.kind_match?
      "#{matched.to_i} #{'Log'.pluralize(matched.to_i)} matched"
    elsif firing.to_i.zero?
      "nothing firing"
    else
      "#{firing} #{'group'.pluralize(firing)} firing"
    end
  end

  def held_notice
    "The run is held, so it compared nothing: #{held_reason}"
  end

  def self.prune
    ranked = select(:id, "ROW_NUMBER() OVER (PARTITION BY monitor_id ORDER BY ran_at DESC, id DESC) AS position")
    where(id: unscoped.from(ranked, :ranked).where("position > ?", KEEP).select(:id)).delete_all
  end
end
