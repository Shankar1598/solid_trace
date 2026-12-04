# frozen_string_literal: true

class Session < ApplicationRecord
  LIFETIME = 24.hours
  REMEMBERED_LIFETIME = 7.days

  belongs_to :user

  def self.lifetime(remember_me:)
    remember_me ? REMEMBERED_LIFETIME : LIFETIME
  end

  def expired?
    expires_at <= Time.current
  end
end
