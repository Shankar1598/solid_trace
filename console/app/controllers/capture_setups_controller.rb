# frozen_string_literal: true

class CaptureSetupsController < ApplicationController
  layout "dashboard"

  before_action :set_current_org

  def show
    render inertia: "Settings/CaptureSetup", props: CaptureSetup.props(
      organization: @current_org,
      version: Rails.application.config.x.solidtrace_version,
      console_url: PublicUrls.console_url(request.base_url),
      ingest_url: PublicUrls.cli_ingest_url(request.base_url)
    )
  end
end
