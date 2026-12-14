# frozen_string_literal: true

# Turns the person's switch "Sign in my Dev environments" on and off. No MCP
# tool and no CLI command does this: it gives a token, so it must stay out
# of a token's reach.
class DevEnvironmentSignInsController < ApplicationController
  before_action :set_current_org
  before_action { raise ActiveRecord::RecordNotFound unless Dispatcher.on?(@current_org) }

  def update
    sign_in.turn_on
    redirect_to settings_page, notice: "Your Dev environments sign in as you from their next start"
  rescue Dispatcher::Refused, Dispatcher::Unavailable => e
    redirect_with_error(FactorySettings.message(e))
  end

  def destroy
    sign_in.turn_off
    redirect_to settings_page, notice: "Your Dev environments no longer sign in as you"
  rescue Dispatcher::Refused, Dispatcher::Unavailable => e
    redirect_with_error("The sign-in token and its child tokens are revoked, but the Dispatcher did not clear its " \
                        "copy: #{e.message}")
  end

  private

  def sign_in
    DevEnvironmentSignIn.new(user: current_user, organization: @current_org)
  end

  def redirect_with_error(why)
    redirect_to settings_page, inertia: { errors: { dev_environment_sign_in: why } }
  end

  def settings_page
    user_path(org_slug: @current_org.slug)
  end
end
