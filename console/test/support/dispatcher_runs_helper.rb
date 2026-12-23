# frozen_string_literal: true

module DispatcherRunsHelper
  # A Go test of cli/dispatcherapi reads the same file, so these rows have the Dispatcher's real shape.
  RUN_ROWS = Rails.root.join("../cli/dispatcherapi/testdata/run-rows.json")
  EVENT_STORE_RUNS = %r{\A#{Regexp.escape(EventStore.base_url)}/api/\d+/runs}

  def shared_run_rows
    JSON.parse(RUN_ROWS.read).fetch("runs")
  end

  def dispatcher_row(id, **fields)
    row = shared_run_rows.find { |shared| shared["ticket_count"].zero? && shared["kind"] == "task" }
    row.merge("id" => id, **fields.stringify_keys)
  end

  # As the Dispatcher does, it gives only the active Runs to a read with active=1.
  def stub_dispatcher_runs(url, runs: shared_run_rows, more: false)
    stub_request(:get, "#{url}/api/v1/runs").with(query: hash_including({})).to_return do |request|
      rows = runs.map(&:stringify_keys)
      rows = rows.select { |row| row["active"] } if request.uri.query_values&.dig("active") == "1"
      { status: 200, headers: { "Content-Type" => "application/json" }, body: { runs: rows, more: more }.to_json }
    end
  end

  def stub_old_dispatcher(url, version: "v0.35.1")
    stub_request(:get, "#{url}/api/v1/runs").with(query: hash_including({}))
      .to_return(status: 200, headers: { "Content-Type" => "application/json" },
                 body: { runs: [ { id: "run_old", state: "done", project: "shop", prompt: "Fix it", title: "Fix it", organization: "acme",
                                   started_by: { id: "7", name: "Ana" }, created_at: "2026-10-01T10:00:00Z", url: "http://console.test/acme/runs/run_old" } ] }.to_json)
    status = stub_request(:get, "#{url}/api/v1/status")
    return status.to_return(status: 500, body: "") unless version

    status.to_return(status: 200, headers: { "Content-Type" => "application/json" },
                     body: { version: version, solidtrace: { url: "http://console.test", token_active: true } }.to_json)
  end

  # EventStore answers each Run read with no Run: a reader that still asks it shows nothing.
  def stub_event_store_runs
    stub_request(:any, EVENT_STORE_RUNS)
      .to_return(status: 200, headers: { "Content-Type" => "application/json" }, body: { runs: [], more: false }.to_json)
  end

  def assert_no_run_read_from_event_store
    assert_not_requested :any, EVENT_STORE_RUNS
  end

  # Gives the query of the one list read that Console sent, with from and to as times.
  def dispatcher_list_query(url, user:, organization:)
    sent = []
    assert_requested(:get, "#{url}/api/v1/runs", query: hash_including({}), times: 1) do |request|
      token = Oauth::ConsoleToken.find_live(request.headers["Authorization"].to_s.delete_prefix("Bearer "))
      sent << request.uri.query_values
      token && token.user == user && token.organization == organization
    end
    sent.last.to_h { |name, value| [ name, %w[from to].include?(name) ? Time.iso8601(value) : value ] }
  end
end
