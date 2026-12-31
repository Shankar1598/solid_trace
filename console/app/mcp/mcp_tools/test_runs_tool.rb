# frozen_string_literal: true

module McpTools
  module TestRunsTool
    private

    def test_runs_view
      unless organization.test_runs_open_to?(user)
        raise ToolError, "The test runs of #{organization.slug} are not open to you. An Organization admin gives access " \
                         "with update_setting organization.test_runs_access."
      end

      TestRunsView.new(project: project)
    end
  end
end
