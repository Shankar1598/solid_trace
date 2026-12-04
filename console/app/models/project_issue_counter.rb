# frozen_string_literal: true

class ProjectIssueCounter < ApplicationRecord
  self.primary_key = :project_id

  belongs_to :project

  def self.next_value_for(project)
    sql = <<~SQL.squish
      INSERT INTO project_issue_counters (project_id, value)
      VALUES (?, 1)
      ON CONFLICT (project_id) DO UPDATE
      SET value = project_issue_counters.value + 1
      RETURNING value
    SQL

    result = connection.exec_query(
      sanitize_sql([ sql, project.id ])
    )
    result.rows.first.first.to_i
  end
end
