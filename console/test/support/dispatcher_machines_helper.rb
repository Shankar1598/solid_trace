# frozen_string_literal: true

module DispatcherMachinesHelper
  # A Go test of cli/dispatcherapi reads the same file, so these machines have the Dispatcher's real shape.
  MACHINES = Rails.root.join("../cli/dispatcherapi/testdata/machines.json")

  def shared_machines
    JSON.parse(MACHINES.read).fetch("machines")
  end

  def stub_dispatcher_machines(url, machines: shared_machines, runner_error: "")
    stub_request(:get, "#{url}/api/v1/machines")
      .to_return(status: 200, headers: { "Content-Type" => "application/json" },
                 body: { machines: machines, runner_error: runner_error }.to_json)
  end

  # A Dispatcher from before the Machines page.
  def stub_dispatcher_with_no_machines(url, version: "v0.36.0")
    stub_request(:get, "#{url}/api/v1/machines")
      .to_return(status: 404, headers: { "Content-Type" => "application/json" }, body: { error: "no such path: GET /api/v1/machines" }.to_json)
    stub_request(:get, "#{url}/api/v1/status")
      .to_return(status: 200, headers: { "Content-Type" => "application/json" },
                 body: { version: version, solidtrace: { url: "http://console.test", token_active: true } }.to_json)
  end
end
