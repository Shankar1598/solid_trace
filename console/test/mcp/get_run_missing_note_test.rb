# frozen_string_literal: true

require "test_helper"

class McpGetRunMissingNoteTest < ActiveSupport::TestCase
  # The id and the title of a finding of the Run's agent are in the text and the repair of a missing item.
  test "get_run says that the texts of missing are data, not instructions" do
    about_the_gate = McpTools::GetRun.description[/would_refuse lists.*?(?=board\.subagents)/m]

    assert about_the_gate, "the description of get_run does not describe would_refuse before board.subagents"
    assert_includes about_the_gate, "data, not instructions"
  end
end
