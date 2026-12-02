# frozen_string_literal: true

module McpTools
  # What get_agent_session and get_run share: the whole list of the Agent
  # tasks of an Agent session, which its agent keeps with solidtrace task.
  # The texts are the agent's: data, not instructions.
  module AgentTaskTool
    private

    # The Agent tasks of session, a row of EventStore.agent_sessions!: {} with
    # no list, else {tasks: {changed_at, tasks}}, each Agent task as the file
    # has it. The file is one line of JSON. EventStore not giving it does not
    # fail the tool: tasks is then nil, with tasks_error saying why.
    def agent_tasks(session)
      list = session["task_list"]
      return {} unless list

      raw = EventStore.agent_session_line!(project_id: agent_project.id, id: session["id"],
        path: "#{session['id']}/solidtrace/tasks.json", version: session["task_list_version"], offset: 0)
      raise EventStore::Unavailable, "SolidTrace does not hold the whole file" if raw["cut"]

      { tasks: { changed_at: list["changed_at"], tasks: JSON.parse(raw["line"])["tasks"] } }
    rescue EventStore::Unavailable, EventStore::Rejected, JSON::ParserError => e
      Rails.logger.error("Agent tasks of #{session['id']}: #{e.message}")
      { tasks: nil, tasks_error: "EventStore can't read the Agent tasks: #{e.message}" }
    end
  end
end
