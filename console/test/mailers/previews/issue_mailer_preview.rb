# frozen_string_literal: true

class IssueMailerPreview < ActionMailer::Preview
  def notify
    IssueMailer.notify
  end
end
