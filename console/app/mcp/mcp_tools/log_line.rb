# frozen_string_literal: true

module McpTools
  module LogLine
    MESSAGE_CHARS = 500
    ATTRIBUTES = 8
    VALUE_CHARS = 100
    PARTS = "time, level, service, id, message, then up to #{ATTRIBUTES} Attributes as name=value".freeze
    PLAIN_NAME = /\A[\w.@-]+\z/

    def self.of(log)
      attributes = log["attributes"].is_a?(Hash) ? log["attributes"] : {}
      parts = [ log["time"], log["level"].presence || "-", log["service"].presence || "-", log["id"],
                JSON.generate(cut(log["message"].to_s, MESSAGE_CHARS)) ]
      parts += attributes.first(ATTRIBUTES).map { |name, value| "#{name_of(name)}=#{value_of(value)}" }
      parts << "+#{attributes.size - ATTRIBUTES} more" if attributes.size > ATTRIBUTES
      parts.join(" ")
    end

    def self.name_of(name)
      PLAIN_NAME.match?(name) ? name : JSON.generate(name)
    end

    def self.value_of(value)
      return JSON.generate(cut(value, VALUE_CHARS)) if value.is_a?(String)

      cut(JSON.generate(value), VALUE_CHARS)
    end

    def self.cut(text, chars)
      text.length > chars ? "#{text[0, chars]}…" : text
    end
  end
end
