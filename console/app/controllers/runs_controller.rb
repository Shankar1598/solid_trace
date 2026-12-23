# frozen_string_literal: true

class RunsController < ApplicationController
  layout "dashboard"

  before_action :open_file_as_full_page, only: :artifacts
  before_action :set_current_org

  # The props of the Run page beside run: the Factory memory, the Build tickets board and the data disk.
  SIDE_PROPS = { run_memory: :memory, run_board: :board, run_data_disk: :data_disk }.freeze

  def index
    view = RunsView.new(user: current_user, organization: @current_org, range: range, filters: RunsView.filters(params),
      view: RunsView.view(params))
    props = view.to_h.merge(settings_path: agent_session_settings_path(org_slug: @current_org.slug))
    # The board reads this page again each 5 seconds, so only a page load makes the Dashboard.
    FactoryDashboard.make_once(organization: @current_org, user: current_user) if props[:rows].present? && !partial_reload?("Runs/Index")
    render inertia: "Runs/Index", props: { runs: props }
  end

  def show
    # The board's poll reloads the props beside run, which need no detail of the Run.
    return render inertia: "Runs/Show", props: poll_props if poll?

    read = run_read
    raise ActiveRecord::RecordNotFound if read.state == "not_found"

    view = RunView.new(organization: @current_org, id: params[:id], answer: read.answer)
    render inertia: "Runs/Show", props: { run: run_props(view, read), **side_props(read.answer, view) }
  end

  def artifacts
    read = run_read
    raise ActiveRecord::RecordNotFound if read.state == "not_found"
    return render plain: "#{read.title}: #{read.message}", status: :service_unavailable unless read.ok?

    view = RunView.new(organization: @current_org, id: params[:id], answer: read.answer)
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

  # A Run needs Agent sessions, and with no Dispatcher URL no Run can exist.
  def run_read
    raise ActiveRecord::RecordNotFound unless @current_org.agent_project && Dispatcher.on?(@current_org)

    RunView.read(user: current_user, organization: @current_org, id: params[:id])
  end

  def run_props(view, read)
    slug = @current_org.slug
    props = view.to_h do |kind, value|
      kind == :agent_session ? agent_session_path(org_slug: slug, id: value) : run_artifacts_path(org_slug: slug, id: params[:id], path: value)
    end
    props[:dispatcher] = read.notice
    props[:list_path] = runs_path(org_slug: slug)
    props[:stop] = { can: read.ok? && view.stoppable?, path: stop_run_path(org_slug: slug, id: params[:id]),
                     sent_state: flash[:run_state].presence }
    props
  end

  # They come from the read of the page, so the page asks the Dispatcher once.
  def side_props(run, view)
    return SIDE_PROPS.transform_values { nil } unless run

    applies = view.environment ? [ :run_data_disk ] : [ :run_memory, :run_board ]
    SIDE_PROPS.to_h { |prop, name| [ prop, (send(name, run) if applies.include?(prop)) ] }
  end

  def poll?
    partial_reload?("Runs/Show") && !request.headers["X-Inertia-Partial-Data"].to_s.split(",").include?("run")
  end

  def poll_props
    read = nil
    SIDE_PROPS.transform_values do |name|
      -> do
        read ||= Dispatcher::Result.of { RunView.dispatcher_run(user: current_user, organization: @current_org, id: params[:id]) }
        send(name, read.answer, read.error)
      end
    end
  end

  def memory(run, error = nil)
    versions = Array(run&.dig("memory")).map do |version|
      version.merge("path" => factory_memory_file_path(org_slug: @current_org.slug, project: version["project"],
        name: version["name"], version: version["version"]))
    end
    { versions: versions, error: error }
  end

  def data_disk(run, error = nil)
    { disk: run && RunView.data_disk(run), error: error }
  end

  def board(run, error = nil)
    { board: run && RunView.board(run), error: error }
  end

  def range
    RunsView.range(range: params[:range], from: params[:from], to: params[:to])
  rescue McpTools::ToolError
    RunsView.range
  end
end
