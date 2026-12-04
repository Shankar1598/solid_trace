# frozen_string_literal: true

class OrganizationMailer < ApplicationMailer
  def invite_link_email(user:, organization:, invited_by:, request_url: nil, console_url: nil)
    request_url ||= console_url
    @user = user
    @organization = organization
    @invited_by = invited_by
    @invite_url = user.invite_url(organization, console_url: PublicUrls.console_url(request_url))

    mail(to: @user.email, subject: "You've been invited to #{@organization.name} on SolidTrace")
  end
end
