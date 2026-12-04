# frozen_string_literal: true

# The user's Personal Bitbucket token on Settings → Account, which a dev
# environment of the user clones, saves and commits with
# (PersonForgeToken). A user sets and clears only their own: Console sends
# each call to the Dispatcher as the signed-in user. The field is
# write-only: the page shows only when the token was set. With no
# Dispatcher URL, each action is 404.
class UserForgeTokensController < ApplicationController
  before_action :set_current_org
  before_action { raise ActiveRecord::RecordNotFound unless Dispatcher.on? }

  def update
    token = params[:token].to_s.strip
    return redirect_with_error("Paste your Personal Bitbucket token.") if token.empty?

    forge_token.set(token)
    redirect_to settings_page, notice: "Personal Bitbucket token set"
  rescue Dispatcher::Refused, Dispatcher::Unavailable => e
    redirect_with_error(FactorySettings.message(e))
  end

  def destroy
    forge_token.clear
    redirect_to settings_page, notice: "Personal Bitbucket token cleared"
  rescue Dispatcher::Refused, Dispatcher::Unavailable => e
    redirect_with_error(FactorySettings.message(e))
  end

  private

  def forge_token
    PersonForgeToken.new(user: current_user, organization: @current_org)
  end

  # The card shows why, from the page's errors, for a set and a clear.
  def redirect_with_error(why)
    redirect_to settings_page, inertia: { errors: { forge_token: why } }
  end

  def settings_page
    user_path(org_slug: @current_org.slug)
  end
end
