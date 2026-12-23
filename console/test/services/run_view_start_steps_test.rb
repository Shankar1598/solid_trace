# frozen_string_literal: true

require "test_helper"

class RunViewStartStepsTest < ActiveSupport::TestCase
  test "the wrapper's start steps have the names of the Step constants of cli/dispatcherapi" do
    go = Rails.root.join("../cli/dispatcherapi/dispatcherapi.go").read
    wrapper_block = go.split(/^const \(/).map { |block| block.split(/^\)/).first }.find { |block| block.match?(/^\s*StepCloned\s*=/) }
    steps = wrapper_block.scan(/^\s*Step\w+\s*=\s*"([^"]*)"/).flatten

    assert_includes McpTools::GetRun.description, "(#{[ "queued", "VM ready", *steps ].join(", ")})"
  end
end
