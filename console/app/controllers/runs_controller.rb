# frozen_string_literal: true

class RunsController < ApplicationController
  layout "dashboard"

  before_action :open_file_as_full_page, only: :artifacts
  before_action :set_current_org

  def index
    view = RunsView.new(organization: @current_org, range: range, filters: RunsView.filters(params))
    props = view.to_h.merge(settings_path: agent_session_settings_path(org_slug: @current_org.slug))
    FactoryDashboard.make_once(organization: @current_org, user: current_user) if props[:rows].present?
    render inertia: "Runs/Index", props: { runs: props }
  end

  def show
    view = RunView.new(organization: @current_org, id: params[:id])
    raise ActiveRecord::RecordNotFound unless view.found?

    slug = @current_org.slug
    props = view.to_h do |kind, value|
      kind == :agent_session ? agent_session_path(org_slug: slug, id: value) : run_artifacts_path(org_slug: slug, id: params[:id], path: value)
    end
    props[:list_path] = runs_path(org_slug: slug)
    props[:stop] = { can: Dispatcher.on?(@current_org) && view.stoppable?, path: stop_run_path(org_slug: slug, id: params[:id]),
                     sent_state: flash[:run_state].presence }
    key, loader = props[:environment].present? ? [ :run_data_disk, method(:data_disk) ] : [ :run_memory, method(:memory) ]
    later = Dispatcher.on?(@current_org) ? InertiaRails.defer { loader.call(params[:id]) } : nil
    render inertia: "Runs/Show", props: { run: props, key => later }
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

  def memory(id)
    result = Dispatcher::Result.of { dispatcher_run(id)["memory"] }
    versions = Array(result.answer).map do |version|
      version.merge("path" => factory_memory_file_path(org_slug: @current_org.slug, project: version["project"],
        name: version["name"], version: version["version"]))
    end
    { versions: versions, error: result.error }
  end

  def data_disk(id)
    result = Dispatcher::Result.of { RunView.data_disk(dispatcher_run(id)) }
    { disk: result.answer, error: result.error }
  end

  def dispatcher_run(id)
    RunView.dispatcher_run(user: current_user, organization: @current_org, id: id)
  end

  def range
    RunsView.range(range: params[:range], from: params[:from], to: params[:to])
  rescue McpTools::ToolError
    RunsView.range
  end
end
