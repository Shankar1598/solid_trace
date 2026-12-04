# frozen_string_literal: true

class LogsController < ApplicationController
  include EventStoreProxy

  rescue_from ChartRuns::Busy, with: :runs_busy

  layout "dashboard"

  before_action :set_current_org
  before_action :set_project, except: :start
  before_action :set_time_range, only: %i[query histogram readable_sql sql]

  def start
    project = @current_org.projects.find_by(id: last_logs_project_ids[@current_org.id.to_s]) ||
      @current_org.projects.order(created_at: :desc).first
    if project
      redirect_to project_logs_path(project, org_slug: @current_org.slug)
    else
      redirect_to projects_path(org_slug: @current_org.slug), notice: "Create a Project to see its Logs."
    end
  end

  def index
    remember_last_logs_project if page_opened?
    render inertia: "Logs/Index", props: {
      project: ProjectOptionSerializer.new(@project).as_json,
      projects: ProjectOptionSerializer.list(@current_org.projects.order(:name)),
      sql_queries_enabled: InstanceSetting.current.sql_queries_enabled?,
      get_started: get_started,
      has_logs: InertiaRails.defer { logs_in_retention? },
    }
  end

  def send_test
    return render json: { error: ProjectKey::AGENT_PROJECT }, status: :unprocessable_content if @project.agent?

    key = project_key
    return render json: { error: "This Project has no key. Add one in its settings, then send a test Log." }, status: :unprocessable_content unless key

    log = test_log
    EventStore.ingest_logs(project_id: @project.id, key: key.public_key, logs: [ log ])
    render json: { time: log[:time] }, status: :created
  end

  def query
    render json: ChartRuns.hold {
      EventStore.query_logs(
        project_id: @project.id,
        query: params[:query].to_s,
        from: @from,
        to: @to,
        cursor: params[:cursor].presence,
        totals: params[:totals] == "1",
        timeout_seconds: RUN_TIMEOUT_SECONDS,
        check_budget: true,
        force: forced?,
        replaces_reads_of: current_user.id.to_s
      )
    }
  end

  def histogram
    bucket = params[:bucket_seconds].presence
    bucket_seconds = bucket && Integer(bucket, 10, exception: false)
    return render json: { error: "bucket_seconds must be a whole number of seconds" }, status: :bad_request if bucket && !bucket_seconds

    render json: ChartRuns.hold {
      EventStore.logs_histogram(
        project_id: @project.id,
        query: params[:query].to_s,
        from: @from,
        to: @to,
        bucket_seconds: bucket_seconds,
        timeout_seconds: RUN_TIMEOUT_SECONDS,
        check_budget: true,
        force: forced?,
        replaces_reads_of: current_user.id.to_s
      )
    }
  end

  def validate
    render json: EventStore.validate_logs_query(project_id: @project.id, query: params[:query].to_s)
  end

  def readable_sql
    render json: EventStore.readable_logs_sql(project_id: @project.id, query: params[:query].to_s, from: @from, to: @to)
  end

  def sql
    render json: ChartRuns.hold {
      EventStore.run_logs_sql(
        project_id: @project.id, sql: params[:sql].to_s, from: @from, to: @to, timeout_seconds: SQL_TIMEOUT_SECONDS
      )
    }
  end

  def show
    log = EventStore.get_log(project_id: @project.id, log_id: params[:id], time: params[:time].presence)
    return head :not_found unless log

    render json: log
  end

  private

  def forced?
    params[:force] == "1"
  end

  def last_logs_project_ids
    session[:last_logs_project_ids] || {}
  end

  def remember_last_logs_project
    session[:last_logs_project_ids] = last_logs_project_ids.merge(@current_org.id.to_s => @project.id)
  end

  def runs_busy
    render json: { error: "Console is busy running other Queries and charts. Run again in a moment." }, status: :service_unavailable
  end

  def project_key
    @project.project_keys.order(:id).first
  end

  def get_started
    if @project.agent?
      {
        kind: "telemetry",
        capture_setup_path: capture_setup_path(org_slug: @current_org.slug, anchor: "telemetry"),
        has_key: project_key.present?,
      }
    else
      { kind: "snippets", url: public_ingest_url, key: project_key&.public_key }
    end
  end

  def logs_in_retention?
    days = @project.log_retention_days || InstanceSetting.current.default_log_retention_days
    now = Time.current
    answer = EventStore.query_logs(
      project_id: @project.id, query: "", from: now - days.days, to: now + 1.hour, limit: 1, timeout_seconds: RUN_TIMEOUT_SECONDS
    )
    answer["logs"].present? || answer["next_cursor"].present?
  rescue EventStore::Unavailable, EventStore::Rejected => e
    Rails.logger.error(e.message)
    nil
  end

  def test_log
    {
      time: Time.current.utc.iso8601(3),
      level: "info",
      service: "solidtrace",
      message: "A test Log from SolidTrace: Logs sent with this Project's key show here.",
      sent_by: current_user.name,
      duration_ms: rand(5..250),
    }
  end

  def set_project
    @project = @current_org.projects.find_by!(slug: params[:project_slug])
  end
end
