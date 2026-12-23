# frozen_string_literal: true

FactoryBot.define do
  factory :organization do
    sequence(:name) { |n| "#{Faker::Company.name} #{n}" }
    slug { name.parameterize }
  end
end
