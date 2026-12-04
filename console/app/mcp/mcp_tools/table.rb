# frozen_string_literal: true

module McpTools
  module Table
    MAX_ROWS = 100
    CELL_CHARS = LogLine::MESSAGE_CHARS
    SHAPE = "its columns and at most #{MAX_ROWS} rows, a long value cut at #{CELL_CHARS} characters".freeze
    COLUMN_KEYS = %w[name type agg bin_seconds].freeze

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
