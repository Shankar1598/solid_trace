# frozen_string_literal: true

class ProjectSeenCursor < ApplicationRecord
  self.primary_key = :project_id

  belongs_to :project
end
