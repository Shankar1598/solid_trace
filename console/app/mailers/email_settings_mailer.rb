# frozen_string_literal: true

require "net/smtp"

class EmailSettingsMailer < ApplicationMailer
  FAILURES = [ Net::SMTPError, Timeout::Error, SocketError, SystemCallError, IOError, OpenSSL::SSL::SSLError ].freeze

  def test_email(to)
    mail(to: to, subject: "SolidTrace test email")
  end

  def self.send_test(to)
    problem = InstanceSetting.current.email_problem
    return problem if problem
    return "#{to} isn't an email address" unless to.to_s.match?(URI::MailTo::EMAIL_REGEXP)

    test_email(to).deliver_now
    nil
  rescue *FAILURES => e
    e.message
  end
end
