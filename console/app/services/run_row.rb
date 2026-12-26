# frozen_string_literal: true

# A row of the Dispatcher's Runs list, with the names that Console's pages and MCP tools use.
module RunRow
  SAME = %w[id state reason active closed machine_kind vm project repository folder base_branch trigger title summary question stage].freeze

  def self.of(row)
    tickets = row["ticket_count"].to_i
    row.slice(*SAME).merge(
      "run_kind" => row["kind"], "actor" => row["started_by"], "pr" => { "url" => row["pr_url"], "outcome" => row["pr_outcome"] },
      "executions" => row["execution_count"], "time" => row["last_event_at"], "time_estimated" => row["last_event_estimated"],
      "tickets" => tickets.positive? ? tickets : nil, "tickets_done" => tickets.positive? ? row["tickets_done"] : nil,
      "subagents" => Array(row["subagents"])
    )
  end
end
