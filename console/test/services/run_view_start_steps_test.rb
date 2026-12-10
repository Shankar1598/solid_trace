# frozen_string_literal: true

require "test_helper"

class RunViewStartStepsTest < ActiveSupport::TestCase
  test "the wrapper's start steps are the Step constants of cli/dispatcherapi" do
    go = Rails.root.join("../cli/dispatcherapi/dispatcherapi.go").read
    steps = go.scan(/^\s*(Step\w+)\s*=\s*"([^"]*)"/).to_h

    assert_equal RunView::WRAPPER_STEPS, steps,
      "Change RunView::WRAPPER_STEPS to the Step constants of cli/dispatcherapi/dispatcherapi.go."
  end
end
