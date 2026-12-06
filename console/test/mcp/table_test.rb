# frozen_string_literal: true

require "test_helper"

# A table EventStore answered, as the MCP server's tools answer it.
class McpTableTest < ActiveSupport::TestCase
  COLUMNS = [ { "name" => "service", "type" => "string", "extra" => 1 }, { "name" => "count_", "type" => "number", "agg" => "count" } ].freeze

  test "keeps each column's name, type and aggregate, and every row of a short table" do
    table = McpTools::Table.compact({ "columns" => COLUMNS, "rows" => [ [ "web", 3 ] ], "truncated" => false })

    assert_equal({ columns: [ { "name" => "service", "type" => "string" }, { "name" => "count_", "type" => "number", "agg" => "count" } ],
                   rows: [ [ "web", 3 ] ] }, table)
  end

  test "answers at most 100 rows, saying how many more there are and whether EventStore cut the table" do
    rows = Array.new(10_000) { |i| [ "service-#{i}", i ] }

    assert_equal "9900 more: narrow the Query.", McpTools::Table.compact({ "columns" => COLUMNS, "rows" => rows })[:more]

    cut = McpTools::Table.compact({ "columns" => COLUMNS, "rows" => rows, "truncated" => true })
    assert_equal 100, cut[:rows].size
    assert_equal "9900 more, and EventStore cut the table at 10000 rows: narrow the Query.", cut[:more]
  end

  test "cuts a long string at 500 characters with an ellipsis, and a long array or object as its JSON" do
    stack = "x" * 64_000
    payload = { "items" => Array.new(100) { |i| "item-#{i}" } }
    rows = [ [ stack, 3, payload, [ 1, 2 ], nil, true ], [ "short", 1, { "a" => 1 }, Array.new(300, 7), nil, false ] ]

    cut = McpTools::Table.compact({ "columns" => COLUMNS, "rows" => rows })[:rows]

    assert_equal [ "#{"x" * 500}…", 3, "#{JSON.generate(payload)[0, 500]}…", [ 1, 2 ], nil, true ], cut[0]
    assert_equal [ "short", 1, { "a" => 1 }, "#{JSON.generate(Array.new(300, 7))[0, 500]}…", nil, false ], cut[1]
  end

  test "of gives records as columns and rows in the order of the keys, with no column that has no value in any row" do
    records = [ { id: "a", note: "", tags: [], meta: {}, gone: nil, count: 0, ok: false, cost: nil },
                { id: "b", note: nil, tags: [], meta: {}, gone: nil, count: 2, ok: true, cost: 1.5 } ]

    table = McpTools::Table.of(records, %i[count id note tags meta gone ok cost])

    assert_equal({ columns: [ { name: "count" }, { name: "id" }, { name: "ok" }, { name: "cost" } ],
                   rows: [ [ 0, "a", false, nil ], [ 2, "b", true, 1.5 ] ] }, table)
    assert_equal({ columns: [], rows: [] }, McpTools::Table.of([], %i[id]))
  end

  test "of cuts a long text at 500 characters, and keeps an array or an object whole" do
    task_list = { "last_done" => Array.new(3) { "t" * 200 } }

    table = McpTools::Table.of([ { "title" => "x" * 600, "task_list" => task_list } ], %w[title task_list])

    assert_equal [ [ "#{"x" * 500}…", task_list ] ], table[:rows]
    assert_equal McpTools::Table.cell_of("x" * 600), table[:rows][0][0], "of cuts a text as compact does"
  end

  test "of does not cut the text of a column in whole, such as an id that a get tool takes" do
    name = "GET /#{"a" * 600}"

    table = McpTools::Table.of([ { name: name, label: name } ], %i[name label], whole: %i[name])

    assert_equal [ [ name, "#{name[0, 500]}…" ] ], table[:rows]
  end

  test "each list tool says how a long text is cut, and which column stays whole" do
    { McpTools::ListRuns => "id", McpTools::ListIssues => "project", McpTools::ListTransactions => "name",
      McpTools::ListAgentSessions => "id" }.each do |tool, whole|
      assert_includes tool.description, "is cut to its first 500 characters and \"…\"; the #{whole} stays whole", tool.name
    end
  end

  test "of reads a record's string and symbol keys with string or symbol keys" do
    records = [ { "id" => "a" }, { id: "b" } ]

    assert_equal [ [ "a" ], [ "b" ] ], McpTools::Table.of(records, %i[id])[:rows]
    assert_equal [ [ "a" ], [ "b" ] ], McpTools::Table.of(records, %w[id])[:rows]
  end
end
