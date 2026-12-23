# frozen_string_literal: true

require_relative "run_details_helper"

# The outcome rows of a Run's PR, as the Dispatcher gives them.
module PrOutcomesHelper
  include RunDetailsHelper

  # A Go test of cli/dispatcherapi reads the same file.
  PR_OUTCOMES = Rails.root.join("../cli/dispatcherapi/testdata/pr-outcomes.json")

  # name is watching, reverted, declined or unknown (the forge gave no value).
  def shared_outcome(name)
    JSON.parse(PR_OUTCOMES.read).fetch(name)
  end

  # The Closed Run whose PR has the outcome row, with the outcome_row event that the Dispatcher recorded last.
  def run_with_outcome(name)
    outcome = shared_outcome(name)
    run = shared_run("task")
    last = run["detail"]["events"].last
    event = last.except("execution.id", "agent.session_id").reject { |key, _| key.start_with?("report.", "message.", "execution.") }
      .merge("event.kind" => "outcome_row", "run.seq" => last["run.seq"] + 1, "event.id" => "#{run["id"]}-#{last["run.seq"] + 1}",
        "message" => "Run #{run["id"]}: outcome_row", "time" => outcome["recorded_at"], "outcome.pr_id" => outcome["pr_id"],
        "outcome.result" => outcome["outcome"], "outcome.final" => outcome["final"], "outcome.open_seconds" => outcome["open_seconds"],
        "outcome.people_commits" => outcome["people_commits"], "outcome.revert_state" => outcome.dig("revert", "state"))
    run["detail"] = run["detail"].merge("outcome" => outcome, "events" => run["detail"]["events"] + [ event ])
    run
  end
end
