# frozen_string_literal: true

class RecoveryCode < ApplicationRecord
  SET_SIZE = 10
  ALPHABET = "0123456789abcdefghjkmnpqrstvwxyz".chars.freeze

  belongs_to :user

  scope :unused, -> { where(used_at: nil) }

  def self.generate
    Array.new(16) { ALPHABET.sample(random: SecureRandom) }.join.scan(/.{4}/).join("-")
  end

  def self.digest(code)
    OpenSSL::Digest::SHA256.hexdigest(code.to_s.downcase.gsub(/[^0-9a-z]/, ""))
  end
end
