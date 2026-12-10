# frozen_string_literal: true

class MonitorMailer < ApplicationMailer
  def notify(message, recipients)
    @message = Notifiers::Message.new(**message.symbolize_keys)

    mail(to: recipients, subject: "[SolidTrace] #{@message.title}")
  end
end
