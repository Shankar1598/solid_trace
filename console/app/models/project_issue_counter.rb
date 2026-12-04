# frozen_string_literal: true

class ProjectIssueCounter < ApplicationRecord
  self.primary_key = :project_id

  belongs_to :project

  def self.next_value_for(project)
    adapter = connection.adapter_name.downcase

    case adapter
    when /postgresql/, /sqlite/
      upsert_with_returning(project)
    when /mysql/
      upsert_mysql(project)
    else
      lock_and_increment(project)
    end
  end

  private_class_method

  def self.upsert_with_returning(project)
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

  def self.upsert_mysql(project)
    lock_and_increment(project)
  end

  def self.lock_and_increment(project)
    transaction do
      counter = find_or_create_by!(project: project)
      counter.with_lock do
        counter.increment!(:value)
        counter.value
      end
    end
  end
end
