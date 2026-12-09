# frozen_string_literal: true

class AgentSessionsController < ApplicationController
  layout "dashboard"

  before_action :set_current_org

  SEARCH_RANGE = "7d"

  def index
    filters = AgentSessionsView.filters(params)
    filters = filters.merge(project: nil, run: nil) unless Dispatcher.on?
    view = AgentSessionsView.new(organization: @current_org, range: range, filters: filters, order: AgentSessionsView.order(params))
    props = view.to_h.merge(settings_path: agent_session_settings_path(org_slug: @current_org.slug))
    props[:can_turn_on] = admin? unless props[:on]
    props[:search] = search_across(@current_org.agent_project)
    props[:review_records] = ReviewRecordsView.of_sessions(organization: @current_org, session_ids: props[:rows].map { |r| r["id"] }) || {} if props[:on]
    render inertia: "AgentSessions/Index", props: { agent_sessions: props }
  end

  # The Agent session page: the header and the first page of the timeline
  # of one Agent session of the Agent Project, and its Artifacts. 404
  # when the Organization has no Agent Project or EventStore has no such
  # Agent session. With step, the place of a step (a link to a message),
  # the timeline starts at that step, and linked_step is its place.
  def show
    view = AgentSessionView.new(organization: @current_org, id: params[:id], place: params[:step])
    if view.found? && !view.place_found? && view.event_store[:available]
      view = AgentSessionView.new(organization: @current_org, id: params[:id])
    end
    raise ActiveRecord::RecordNotFound unless view.found?

    slug = @current_org.slug
    parent = view.header&.dig("parent_session_id").presence
    records = view.header && ReviewRecordsView.of_sessions(organization: @current_org, session_ids: [ params[:id] ])
    props = view.to_h.merge(
      list_path: agent_sessions_path(org_slug: slug),
      timeline_path: agent_session_timeline_path(org_slug: slug, id: params[:id]),
      line_path: agent_session_line_path(org_slug: slug, id: params[:id]),
      parent_path: parent && agent_session_path(org_slug: slug, id: parent),
      review_record: records&.dig(params[:id].downcase),
      review_record_known: !records.nil?,
      artifacts: Artifact.of_sessions(@current_org, [ params[:id] ]),
      linked_step: view.place,
    )
    render inertia: "AgentSessions/Show", props: { agent_session: props }
  end

  def timeline
    view = AgentSessionView.new(organization: @current_org, id: params[:id], path: params[:path], cursor: params[:cursor],
      search: params[:search], order: params[:order])
    raise ActiveRecord::RecordNotFound unless view.found?

    event_store = view.event_store
    return render json: { error: event_store[:error] }, status: :service_unavailable unless event_store[:available]

    render json: view.timeline_h
  end

  def line
    version = Integer(params[:version].to_s, 10, exception: false)
    offset = Integer(params[:offset].to_s, 10, exception: false)
    raise ActiveRecord::RecordNotFound if params[:path].blank? || version.nil? || offset.nil? || version.negative? || offset.negative?

    raw = AgentSessionView.new(organization: @current_org, id: params[:id]).raw_line(path: params[:path], version: version, offset: offset)
    raise ActiveRecord::RecordNotFound unless raw

    render json: { line: raw["line"], cut: raw["cut"] == true }
  rescue EventStore::Unavailable => e
    Rails.logger.error("Agent session line: #{e.message}")
    render json: { error: "EventStore can't read the line: #{e.message}" }, status: :service_unavailable
  end

  private

  def search_across(project)
    project && { logs_path: project_logs_path(project, org_slug: @current_org.slug), project: project.slug, range: SEARCH_RANGE }
  end

  def range
    AgentSessionsView.range(range: params[:range], from: params[:from], to: params[:to])
  rescue McpTools::ToolError
    AgentSessionsView.range
  end

  def admin?
    @current_org.organization_users.find_by(user: current_user)&.admin? || false
  end
end
