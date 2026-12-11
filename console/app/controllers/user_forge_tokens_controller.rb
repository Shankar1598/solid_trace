# frozen_string_literal: true

class UserForgeTokensController < ApplicationController
  before_action :set_current_org
  before_action { raise ActiveRecord::RecordNotFound unless Dispatcher.on?(@current_org) }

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

  def redirect_with_error(why)
    redirect_to settings_page, inertia: { errors: { forge_token: why } }
  end

  def settings_page
    user_path(org_slug: @current_org.slug)
  end
end
