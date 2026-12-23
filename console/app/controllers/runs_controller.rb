# frozen_string_literal: true

class RunsController < ApplicationController
  layout "dashboard"

  before_action :open_file_as_full_page, only: :artifacts
  before_action :set_current_org

  LATER_PROPS = { run_memory: :memory, run_board: :board, run_data_disk: :data_disk }.freeze

  def index
    view = RunsView.new(user: current_user, organization: @current_org, range: range, filters: RunsView.filters(params),
      view: RunsView.view(params))
    props = view.to_h.merge(settings_path: agent_session_settings_path(org_slug: @current_org.slug))
    # The board reads this page again each 5 seconds, so only a page load makes the Dashboard.
    FactoryDashboard.make_once(organization: @current_org, user: current_user) if props[:rows].present? && !partial_reload?("Runs/Index")
    render inertia: "Runs/Index", props: { runs: props }
  end

  def show
    view = RunView.new(organization: @current_org, id: params[:id])
    run = -> { @run_props ||= run_props(view) }
    keys = partial_reload?("Runs/Show") ? LATER_PROPS.keys : later_keys(run.call[:environment].present?)
    render inertia: "Runs/Show", props: { run: run, **later_props(keys) }
  end

  def artifacts
    view = RunView.new(organization: @current_org, id: params[:id])
    raise ActiveRecord::RecordNotFound unless view.found?

    path = params[:path].to_s
    session_id = view.artifact_session(path)
    raise ActiveRecord::RecordNotFound unless session_id

    body, type = EventStore.agent_artifacts!(project_id: view.project.id, session_id: session_id, path: path)
    image = RunView::IMAGE_TYPES.include?(File.extname(path).downcase)
    response.headers["X-Content-Type-Options"] = "nosniff"
    send_data body, type: image ? type : "application/octet-stream", filename: File.basename(path),
      disposition: image ? "inline" : "attachment"
  rescue EventStore::NotFound
    raise ActiveRecord::RecordNotFound
  rescue EventStore::Unavailable, EventStore::Rejected => e
    render plain: "EventStore can't read the Artifact: #{e.message}", status: :service_unavailable
  end

  def stop
    raise ActiveRecord::RecordNotFound unless Dispatcher.on?(@current_org)

    answer = Dispatcher.new(user: current_user, organization: @current_org)
      .request(:post, "/api/v1/runs/#{ERB::Util.url_encode(params[:id])}/stop")
    state = answer.is_a?(Hash) ? answer["state"].to_s : ""
    flash[:run_state] = state if state.present?
    redirect_to run_path(org_slug: @current_org.slug, id: params[:id]), notice: "The Dispatcher stopped the Run."
  rescue Dispatcher::Refused, Dispatcher::Unavailable => e
    redirect_to run_path(org_slug: @current_org.slug, id: params[:id]), alert: "The Dispatcher did not stop the Run: #{e.message}"
  end

  private

  def partial_reload?(component)
    request.headers["X-Inertia-Partial-Component"] == component
  end

  def run_props(view)
    raise ActiveRecord::RecordNotFound unless view.found?

    slug = @current_org.slug
    props = view.to_h do |kind, value|
      kind == :agent_session ? agent_session_path(org_slug: slug, id: value) : run_artifacts_path(org_slug: slug, id: params[:id], path: value)
    end
    props[:list_path] = runs_path(org_slug: slug)
    props[:stop] = { can: Dispatcher.on?(@current_org) && view.stoppable?, path: stop_run_path(org_slug: slug, id: params[:id]),
                     sent_state: flash[:run_state].presence }
    props
  end

  def later_keys(environment)
    environment ? [ :run_data_disk ] : [ :run_memory, :run_board ]
  end

  def later_props(keys)
    loaders = LATER_PROPS.slice(*keys)
    return loaders.transform_values { nil } unless Dispatcher.on?(@current_org)

    loaders.transform_values { |name| InertiaRails.defer { send(name, params[:id]) } }
  end

  def memory(id)
    read = dispatcher_read(id)
    versions = Array(read.answer&.dig("memory")).map do |version|
      version.merge("path" => factory_memory_file_path(org_slug: @current_org.slug, project: version["project"],
        name: version["name"], version: version["version"]))
    end
    { versions: versions, error: read.error }
  end

  def data_disk(id)
    read = dispatcher_read(id)
    { disk: read.answer && RunView.data_disk(read.answer), error: read.error }
  end

  def board(id)
    read = dispatcher_read(id)
    { board: read.answer && RunView.board(read.answer), error: read.error }
  end

  def dispatcher_read(id)
    @dispatcher_reads ||= {}
    @dispatcher_reads[id] ||= Dispatcher::Result.of do
      RunView.dispatcher_run(user: current_user, organization: @current_org, id: id)
    end
  end

  def range
    RunsView.range(range: params[:range], from: params[:from], to: params[:to])
  rescue McpTools::ToolError
    RunsView.range
  end
end
