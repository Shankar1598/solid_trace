# frozen_string_literal: true

module ApiTokenFields
  extend ActiveSupport::Concern

  SCALAR = [ String, Integer, NilClass ].freeze

  private

  def scalar(fields, key)
    value = fields[key]
    raise ArgumentError, "Give #{key} as one value." unless SCALAR.any? { |kind| value.is_a?(kind) }

    value
  end

  def list(fields, key)
    value = fields[key]
    return if value.nil?
    raise ArgumentError, "Give #{key} as a list." unless value.is_a?(Array)

    value.map { |item| SCALAR.any? { |kind| item.is_a?(kind) } ? item : item.to_s }
  end
end
