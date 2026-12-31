# frozen_string_literal: true

# Rows as EventStore answers the Queries of TestRunsView, and a stub that answers them.
module TestRunAnswers
  def event_line(event, batch: "0", at: "2026-04-12T01:00:00Z", run_id: "nightly-0412", **fields)
    { "run_id" => run_id, "batch" => batch, "event" => event, "last" => at, "status" => nil, "spec" => nil, "title" => nil,
      "planned" => nil, "not_run" => nil, "refs" => "web main@1a2b3c" }.merge(fields.stringify_keys)
  end

  def started_line(planned: 1, **options)
    event_line("batch_started", planned: planned, **options)
  end

  def result_line(status = "passed", title: "adds an item", spec: "cart.spec.ts", **options)
    event_line("test_result", status: status, title: title, spec: spec, **options)
  end

  def ended_line(status = "passed", planned: 1, not_run: 0, **options)
    event_line("batch_ended", status: status, planned: planned, not_run: not_run, **options)
  end

  # One part that did all its cases.
  def passed_part(batch: "0", **options)
    [ started_line(batch: batch, **options), result_line(batch: batch, **options), ended_line(batch: batch, **options) ]
  end

  def activity_of(lines)
    lines.group_by { |line| line.values_at("run_id", "batch") }.map do |(run_id, batch), rows|
      times = rows.pluck("last").sort
      { "run_id" => run_id, "batch" => batch, "first" => times.first, "last" => times.last }
    end
  end

  def stub_test_run_queries(project, lines, activity: activity_of(lines))
    stub_request(:post, "#{EventStore.base_url}/api/#{project.id}/logs/query").to_return do |request|
      query = JSON.parse(request.body).fetch("query")
      rows =
        if query.include?("summarize first = min(time), last = max(time)") then activity
        elsif query.include?("summarize first = min(time)") then [ { "first" => activity.pluck("first").min } ]
        else lines
        end
      { status: 200, body: { table: table_of(rows) }.to_json }
    end
  end

  def table_of(rows, truncated: false)
    names = rows.flat_map(&:keys).uniq
    { columns: names.map { |name| { name: name } }, rows: rows.map { |row| row.values_at(*names) }, truncated: truncated }
  end
end
