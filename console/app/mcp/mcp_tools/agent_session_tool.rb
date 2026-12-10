# frozen_string_literal: true

module McpTools
  module AgentSessionTool
    SESSION_ID = /\A\h{8}-\h{4}-\h{4}-\h{4}-\h{12}\z/

    private

    def agent_project
      organization.agent_project ||
        raise(ToolError, "Agent sessions are off in #{organization.slug}, so it has no Agent sessions. " \
                         "An Admin turns them on in Settings → Agent sessions.")
    end

    def require_event_store!(view)
      store = view.event_store
      raise ToolError, "#{store[:error]}. Try again shortly." unless store[:available]
    end
  end
end
