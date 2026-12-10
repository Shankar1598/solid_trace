# frozen_string_literal: true

module McpTools
  module AgentTaskTool
    private

    def agent_tasks(session)
      return {} unless session["task_list"]

      raw = EventStore.agent_session_line!(project_id: agent_project.id, id: session["id"],
        path: "#{session['id']}/solidtrace/tasks.json", version: session["task_list_version"], offset: 0)
      return { tasks: nil, tasks_error: "SolidTrace does not hold the whole list." } if raw["cut"]

      { tasks: JSON.parse(raw["line"])["tasks"] }
    rescue EventStore::Unavailable, EventStore::Rejected, JSON::ParserError => e
      Rails.logger.error("Agent tasks of #{session['id']}: #{e.message}")
      { tasks: nil, tasks_error: "EventStore can't read the Agent tasks: #{e.message}" }
    end
  end
end
