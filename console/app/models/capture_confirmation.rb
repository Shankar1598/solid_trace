# frozen_string_literal: true

class CaptureConfirmation < ApplicationRecord
  belongs_to :project
  belongs_to :user, optional: true

  scope :newest_first, -> { order(id: :desc) }
end
