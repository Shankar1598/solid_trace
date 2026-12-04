# frozen_string_literal: true

module McpTools
  # A table EventStore answered, as a tool answers it: a header of its
  # columns, at most MAX_ROWS of its rows, and how many more there are. A
  # long cell is cut, as a Log's line cuts its message, so grouping by
  # message stays a small answer.
  module Table
    MAX_ROWS = 100
    CELL_CHARS = LogLine::MESSAGE_CHARS
    # What a table answer holds, for the tools' descriptions.
    SHAPE = "its columns and at most #{MAX_ROWS} rows, a long value cut at #{CELL_CHARS} characters".freeze
    # What a tool keeps of a column: its name and type, the aggregate it holds
    # and, on a time bin column, the bin's size.
    COLUMN_KEYS = %w[name type agg bin_seconds].freeze

    # {columns:, rows:} and, past MAX_ROWS or when EventStore cut the table,
    # more, saying how many rows were left out.
    def self.compact(table)
      rows = Array(table["rows"])
      answer = { columns: Array(table["columns"]).map { |column| column.slice(*COLUMN_KEYS) },
                 rows: rows.first(MAX_ROWS).map { |row| row.map { |cell| cell_of(cell) } } }
      more = [ rows.size - MAX_ROWS, 0 ].max

      if table["truncated"]
        answer[:more] = "#{more} more, and EventStore cut the table at #{rows.size} rows: narrow the Query."
      elsif more.positive?
        answer[:more] = "#{more} more: narrow the Query."
      end
      answer
    end

    # A list tool's records as a table, {columns: [{name:}], rows:}, with
    # each key sent once: a column for each of keys, in that order, but
    # those that have no value (nil, "", [] or {}) in any row. A long text is
    # cut, as cell_of cuts it. An array or an object stays whole: each tool
    # that gives one keeps its texts short.
    def self.of(records, keys)
      keys = keys.reject { |key| records.all? { |record| empty?(record[key]) } }
      { columns: keys.map { |key| { name: key.to_s } },
        rows: records.map { |record| keys.map { |key| record[key].is_a?(String) ? LogLine.cut(record[key], CELL_CHARS) : record[key] } } }
    end

    def self.empty?(value)
      value.nil? || (value.respond_to?(:empty?) && value.empty?)
    end
    private_class_method :empty?

    # A string past CELL_CHARS cut with "…", and an array or an object past
    # it as its JSON, cut the same way.
    def self.cell_of(cell)
      case cell
      when String then LogLine.cut(cell, CELL_CHARS)
      when Array, Hash
        json = JSON.generate(cell)
        json.length > CELL_CHARS ? LogLine.cut(json, CELL_CHARS) : cell
      else cell
      end
    end
  end
end
