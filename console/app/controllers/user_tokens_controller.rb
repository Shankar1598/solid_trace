# frozen_string_literal: true

# Sets and clears the person's own token of one kind (the route's kind) at
# the Dispatcher.
class UserTokensController < ApplicationController
  before_action :set_current_org
  before_action { raise ActiveRecord::RecordNotFound unless Dispatcher.on?(@current_org) }

  def update
    token = params[:token].to_s.strip
    return redirect_with_error("Paste your #{name}.") if token.empty?

    person_token.set(token)
    redirect_to settings_page, notice: "#{name} set"
  rescue Dispatcher::Refused, Dispatcher::Unavailable => e
    redirect_with_error(FactorySettings.message(e))
  end

  def destroy
    person_token.clear
    redirect_to settings_page, notice: "#{name} cleared"
  rescue Dispatcher::Refused, Dispatcher::Unavailable => e
    redirect_with_error(FactorySettings.message(e))
  end

  private

  def kind
    request.path_parameters.fetch(:kind)
  end

  def name
    PersonToken::KINDS.fetch(kind)[:name]
  end

  def person_token
    PersonToken.new(kind: kind, user: current_user, organization: @current_org)
  end

  def redirect_with_error(why)
    redirect_to settings_page, inertia: { errors: { kind => why } }
  end

  def settings_page
    user_path(org_slug: @current_org.slug)
  end
end
