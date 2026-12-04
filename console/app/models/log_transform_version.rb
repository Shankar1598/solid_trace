# frozen_string_literal: true

class LogTransformVersion < ApplicationRecord
  MAX_PROGRAM_BYTES = 64.kilobytes

  belongs_to :project
  belongs_to :user, optional: true

  validate :program_fits

  scope :newest_first, -> { order(id: :desc) }

  private

  def program_fits
    errors.add(:program, "is over 64 KB") if program.to_s.bytesize > MAX_PROGRAM_BYTES
  end
end
