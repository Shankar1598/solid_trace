# frozen_string_literal: true

require "test_helper"

class RunDetailTest < ActiveSupport::TestCase
  def event(seq, attributes = {})
    { "time" => "2026-12-15T10:00:0#{seq}Z", "attributes" => { "run.seq" => seq, "event.kind" => "running" }.merge(attributes) }
  end

  def run_of(events)
    RunDetail.new({ "run" => { "id" => "r1", "time" => "2026-12-15T10:00:09Z" }, "events" => events }).run
  end

  test "the model and the effort of the Run come from the latest event that has them" do
    events = [ event(1, "run.model" => "opus", "run.effort" => "max"), event(2, "run.model" => "sonnet", "run.effort" => "low"), event(3) ]

    assert_equal [ "sonnet", "low" ], run_of(events).values_at("model", "effort")
  end

  test "a Run with only an effort has an empty model and that effort" do
    assert_equal [ "", "max" ], run_of([ event(1, "run.effort" => "max"), event(2) ]).values_at("model", "effort")
  end

  test "a Run with no choice has an empty model and effort" do
    assert_equal [ "", "" ], run_of([ event(1) ]).values_at("model", "effort")
  end
end
