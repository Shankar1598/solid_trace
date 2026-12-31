# frozen_string_literal: true

require "test_helper"

class TestRunTest < ActiveSupport::TestCase
  include TestRunAnswers

  NOW = Time.utc(2026, 4, 12, 1, 30)

  test "passed: each part started and ended passed, with a result for each planned case" do
    run = test_run(passed_part(batch: "0") + passed_part(batch: "1"))

    assert_equal "passed", run.state
    assert_not run.active?
    assert_equal [ 2, 2, 0, 0, 2 ], [ run.planned, run.done, run.failed, run.flaky, run.parts_ended ]
    assert_equal "web main@1a2b3c", run.refs
  end

  test "failed: a case failed and all parts ended" do
    run = test_run(passed_part(batch: "0") + [ started_line(batch: "1"), result_line("failed", batch: "1"), ended_line("failed", batch: "1") ])

    assert_equal "failed", run.state
    assert_equal 1, run.failed
    assert_not run.active?
  end

  test "running: a part has not ended, also when a case of it has failed" do
    run = test_run(passed_part(batch: "0") + [ started_line(batch: "1", planned: 2), result_line("failed", batch: "1") ])

    assert_equal "running", run.state
    assert run.active?
    assert_equal [ 3, 2, 1 ], [ run.planned, run.done, run.parts_ended ]
  end

  test "not complete: a part ended with another status" do
    {
      "not_started" => "The tests did not start",
      "stopped" => "The tests stopped before their end",
      "timedout" => "The tests reached their time limit",
      "interrupted" => "The tests were interrupted",
      "something_new" => "The tests ended with status something_new",
    }.each do |status, problem|
      run = test_run([ started_line, result_line, ended_line(status) ])

      assert_equal "not_complete", run.state, status
      assert_includes run.parts.sole.problems, problem
    end
  end

  test "not complete: a part that did not start has only its end line" do
    run = test_run(passed_part(batch: "0") + [ event_line("batch_ended", batch: "1", status: "not_started") ])

    assert_equal "not_complete", run.state
    assert_equal [ "The tests did not start" ], run.parts.last.problems
  end

  test "not complete: a part has no case" do
    run = test_run([ started_line(planned: 0), ended_line("no_cases", planned: 0) ])

    assert_equal "not_complete", run.state
    assert_equal [ "There were no cases to run" ], run.parts.sole.problems

    run = test_run([ started_line(planned: 0), ended_line(planned: 0) ])

    assert_equal "not_complete", run.state
    assert_equal [ "No case has a result" ], run.parts.sole.problems
  end

  test "not complete: a part ended as failed with no failed case" do
    run = test_run([ started_line, result_line, ended_line("failed") ])

    assert_equal "not_complete", run.state
    assert_equal [ "The tests ended as failed, with no failed case" ], run.parts.sole.problems
  end

  test "not complete: a planned case has no result, even when the part says passed" do
    run = test_run([ started_line(planned: 3), result_line, ended_line(planned: 3) ])

    assert_equal "not_complete", run.state
    assert_equal [ "2 cases with no result" ], run.parts.sole.problems

    run = test_run([ started_line, result_line, ended_line(not_run: 1) ])

    assert_equal [ "1 case with no result" ], run.parts.sole.problems
  end

  test "not complete: an ended part never said that it started" do
    run = test_run([ result_line, ended_line ])

    assert_equal "not_complete", run.state
    assert_equal [ "No start line came" ], run.parts.sole.problems
  end

  test "not complete: a batch_error, also while the part still works, which stays active" do
    lines = [ started_line(planned: 2), event_line("batch_error", error: "cart.spec.ts does not load") ]
    run = test_run(lines)

    assert_equal "not_complete", run.state
    assert run.active?
    assert_equal [ { batch: "0", error: "cart.spec.ts does not load" } ], run.errors
  end

  test "not complete wins over failed" do
    run = test_run([ started_line, result_line("failed"), ended_line("failed"), event_line("batch_error", error: "teardown") ])

    assert_equal "not_complete", run.state
    assert_equal 1, run.failed
  end

  test "a part with no Log for 60 minutes is silent, and a later Log brings it back" do
    lines = [ started_line(planned: 2, at: "2026-04-12T00:30:00Z") ]

    silent = test_run(lines)
    assert_equal "not_complete", silent.state
    assert_equal "silent", silent.parts.sole.state
    assert_equal [ "No Log for 60 minutes" ], silent.parts.sole.problems
    assert_not silent.active?

    assert_equal "running", test_run(lines, now: NOW - 1.second).state

    back = test_run(lines, activity: [ { "batch" => "0", "first" => "2026-04-12T00:30:00Z", "last" => "2026-04-12T01:29:00Z" } ])
    assert_equal "running", back.state
  end

  test "a missing part number is waited for while another part works, and then did not come" do
    working = test_run(passed_part(batch: "0") + [ started_line(batch: "2") ])

    assert_equal "running", working.state
    assert_equal %w[0 1 2], working.parts.map(&:batch)
    assert_equal "not_seen", working.parts[1].state

    ended = test_run(passed_part(batch: "0") + passed_part(batch: "2"))

    assert_equal "not_complete", ended.state
    assert_equal [ "This part did not come" ], ended.parts[1].problems
    assert_not ended.active?
  end

  test "a part that sent only app Logs is known, and runs" do
    run = test_run(passed_part(batch: "0"), activity: [
      { "batch" => "1", "first" => "2026-04-12T00:59:00Z", "last" => "2026-04-12T01:29:00Z" }
    ])

    assert_equal "running", run.state
    assert_equal Time.utc(2026, 4, 12, 0, 59), run.started_at
  end

  test "a line that comes two times counts once, and the last line of a case stays" do
    lines = [
      started_line(planned: 2),
      result_line("failed", at: "2026-04-12T01:01:00Z"), result_line("passed", at: "2026-04-12T01:02:00Z"),
      result_line("passed", at: "2026-04-12T01:02:00Z"),
      result_line("flaky", title: "pays", at: "2026-04-12T01:03:00Z"), result_line("flaky", title: "pays", at: "2026-04-12T01:03:00Z"),
      ended_line(planned: 2)
    ]
    run = test_run(lines)

    assert_equal "passed", run.state
    assert_equal [ 2, 0, 1 ], [ run.done, run.failed, run.flaky ]
  end

  test "the suites of a part are in the order that they ran, and the newest one is at work until the part ends" do
    lines = [
      started_line(planned: 5, at: "2026-04-12T01:00:00Z"),
      result_line("failed", spec: "search.spec.ts", at: "2026-04-12T01:01:00Z"),
      result_line("skipped", spec: "search.spec.ts", title: "sorts", at: "2026-04-12T01:02:00Z"),
      result_line("flaky", at: "2026-04-12T01:03:00Z"),
      result_line("passed", title: "pays", at: "2026-04-12T01:04:00Z")
    ]
    running = test_run(lines)

    assert_equal [
      { spec: "search.spec.ts", done: 2, failed: 1, flaky: 0, working: false },
      { spec: "cart.spec.ts", done: 2, failed: 0, flaky: 1, working: true }
    ], running.parts.sole.suites
    assert_equal [ 1, 1, 1, 1, 1 ], running.summary.values_at(:passed, :failed, :flaky, :skipped, :suites_done)

    ended = test_run(lines + [ ended_line("failed", planned: 4, at: "2026-04-12T01:05:00Z") ])

    assert_equal [ false, false ], ended.parts.sole.suites.pluck(:working)
    assert_equal 2, ended.suites_done
  end

  test "the same spec in another part is another suite" do
    assert_equal 2, test_run(passed_part(batch: "0") + passed_part(batch: "1")).suites_done
  end

  test "the same title in another part is another case" do
    run = test_run(passed_part(batch: "0") + passed_part(batch: "1"))

    assert_equal 2, run.done
  end

  test "a part that starts again after its end works again" do
    lines = passed_part + [ started_line(at: "2026-04-12T01:10:00Z") ]

    assert_equal "running", test_run(lines).state
  end

  test "failed and flaky cases keep only web links" do
    run = test_run([
      started_line(planned: 2),
      result_line("failed", screenshot: "https://files.test/a.png", video: "javascript:alert(1)", error: "boom",
        case_id: "CART-1", duration_seconds: 3, attempts: 2),
      result_line("flaky", title: "pays", screenshot: "file:///tmp/a.png", video: "HTTP://files.test/a.webm"),
      ended_line("failed", planned: 2)
    ]).to_h

    failed = run[:failed_cases].sole
    assert_equal [ "0", "CART-1", "boom", 3, 2 ], failed.values_at(:batch, :case_id, :error, :duration_seconds, :attempts)
    assert_equal [ "https://files.test/a.png", nil ], failed.values_at(:screenshot, :video)
    assert_equal [ nil, "HTTP://files.test/a.webm" ], run[:flaky_cases].sole.values_at(:screenshot, :video)
  end

  test "a part number that is an id or a date adds no missing parts" do
    run = test_run(passed_part(batch: "20260412"))

    assert_equal [ "20260412" ], run.parts.map(&:batch)
    assert_equal "passed", run.state
  end

  test "a part number with a zero before it is the same number" do
    run = test_run(passed_part(batch: "00") + passed_part(batch: "01"))

    assert_equal %w[00 01], run.parts.map(&:batch)
    assert_equal "passed", run.state
  end

  test "a Log of the run with no batch is not a part" do
    run = test_run(passed_part, activity: [ { "run_id" => "nightly-0412", "batch" => nil, "first" => "2026-04-12T00:50:00Z", "last" => "2026-04-12T01:05:00Z" } ])

    assert_equal [ "0" ], run.parts.map(&:batch)
    assert_equal "passed", run.state
  end

  test "the planned count of the end line is used when the start line has none" do
    run = test_run([ started_line(planned: nil), result_line, ended_line(planned: 10) ])

    assert_equal [ 10, "not_complete" ], [ run.planned, run.state ]
  end

  test "a count that is not a number does not break the run" do
    run = test_run([ started_line(planned: true), result_line("failed", duration_seconds: [ 1 ], attempts: "x"), ended_line("failed", planned: [ 1 ], not_run: true) ])

    assert_equal [ "failed", 0 ], [ run.state, run.planned ]
    assert_equal [ nil, nil ], run.to_h[:failed_cases].sole.values_at(:duration_seconds, :attempts)
  end

  private

  def test_run(lines, activity: [], now: NOW)
    own = activity_of(lines).reject { |row| activity.any? { |given| given["batch"] == row["batch"] } }
    TestRun.new(id: "nightly-0412", lines: lines, activity: own + activity, now: now)
  end
end
