# frozen_string_literal: true

class NormalizeUserEmails < ActiveRecord::Migration[8.1]
  class User < ActiveRecord::Base
    self.table_name = "users"
  end

  def up
    User.where.not(email: nil).order(:id).group_by { |user| user.email.strip.downcase }.each do |email, users|
      keeper = users.find { |user| user.email == email } || users.first
      (users - [ keeper ]).each do |user|
        say "Left as typed, since user #{keeper.id} has #{email}: user #{user.id} (#{user.email}). Merge them by hand."
      end
      keeper.update_columns(email: email) unless keeper.email == email
    end
  end

  def down
  end
end
