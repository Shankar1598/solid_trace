# frozen_string_literal: true

class ApplicationMailer < ActionMailer::Base
  default from: -> { InstanceSetting.current.mail_from || "from@example.com" },
    delivery_method_options: -> { InstanceSetting.current.smtp_options if delivery_method == :smtp }
  layout "mailer"

  def default_url_options
    @default_url_options ||= super.merge(PublicUrls.console_url_options || {})
  end

  def self.configured?
    !Rails.env.production? || InstanceSetting.current.email_set_up?
  end
end
