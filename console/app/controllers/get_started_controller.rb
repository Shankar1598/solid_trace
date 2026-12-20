# frozen_string_literal: true

class GetStartedController < ApplicationController
  layout "dashboard"
  before_action :set_current_org

  def show
    steps = GetStarted.new(user: current_user, organization: @current_org, console_url: console_url,
                           ingest_url: PublicUrls.cli_ingest_url(request.base_url))
    render inertia: "Settings/GetStarted", props: {
      recording: -> { steps.recording },
      machine: -> { steps.machine },
      machine_done: steps.capture_on? ? InertiaRails.defer(group: "machine") { steps.machine_done } : false,
      dev_environments: -> { steps.dev_environments },
      forge_token: steps.factory_on? ? InertiaRails.defer(group: "forge_token") { steps.forge_token } : nil,
      mcp: -> { steps.mcp },
    }
  end
end
