# frozen_string_literal: true

class MachinesController < ApplicationController
  layout "dashboard"

  before_action :set_current_org

  def index
    read = DispatcherRead.of_machines(user: current_user, organization: @current_org)
    render inertia: "Machines/Index", props: { machines: {
      dispatcher: read.notice, rows: read.machines, runner_error: read.runner_error,
    } }
  end
end
