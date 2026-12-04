# frozen_string_literal: true

namespace :users do
  desc "Remove a user's Two-factor (Authenticator app, Passkeys, Recovery codes), end their Sessions and sign out their Signed-in clients: EMAIL=<their email>"
  task reset_two_factor: :environment do
    email = ENV["EMAIL"].to_s.strip.downcase
    abort "Give EMAIL=<a user's email>." if email.empty?
    user = User.find_by(email: email) || abort("No user has the email #{email}.")

    user.reset_two_factor
    puts "Two-factor is off for #{user.email}, their Sessions have ended and their Signed-in clients are signed out: they sign in with their password alone."
  end
end
