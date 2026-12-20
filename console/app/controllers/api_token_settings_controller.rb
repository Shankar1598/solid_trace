# frozen_string_literal: true

class ApiTokenSettingsController < ApplicationController
  layout "dashboard"
  before_action :set_current_org

  def show
    render inertia: "Settings/ApiTokens", props: ApiTokensPage.props(user: current_user, console_url: console_url)
  end
end
