# frozen_string_literal: true

module McpTools
  module Table
    MAX_ROWS = 100
    CELL_CHARS = LogLine::MESSAGE_CHARS
    SHAPE = "its columns and at most #{MAX_ROWS} rows, a long value cut at #{CELL_CHARS} characters".freeze
    CUT = "A text longer than #{CELL_CHARS} characters is cut to its first #{CELL_CHARS} characters and \"…\"".freeze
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

    def self.of(records, keys, whole: [])
      keys = keys.reject { |key| records.all? { |record| empty?(value_of(record, key)) } }
      whole = whole.map(&:to_s)
      { columns: keys.map { |key| { name: key.to_s } },
        rows: records.map do |record|
          keys.map do |key|
            value = value_of(record, key)
            value.is_a?(String) && whole.exclude?(key.to_s) ? cut(value) : value
          end
        end }
    end

    def self.cell_of(cell)
      case cell
      when String then cut(cell)
      when Array, Hash
        json = JSON.generate(cell)
        json.length > CELL_CHARS ? cut(json) : cell
      else cell
      end
    end

    def self.cut(text)
      LogLine.cut(text, CELL_CHARS)
    end

    def self.value_of(record, key)
      record.fetch(key.to_s) { record[key.to_sym] }
    end

    def self.empty?(value)
      value.nil? || (value.respond_to?(:empty?) && value.empty?)
    end
    private_class_method :cut, :value_of, :empty?
  end
end
