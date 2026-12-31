# frozen_string_literal: true

class TestRunsController < ApplicationController
  layout "dashboard"

  before_action :set_current_org
  before_action :require_access
  before_action :set_project, except: :start

  def start
    project = @current_org.projects.find_by(id: last_test_runs_project_ids[@current_org.id.to_s]) ||
      @current_org.projects.order(created_at: :desc).first
    if project
      redirect_to project_test_runs_path(project, org_slug: @current_org.slug)
    else
      redirect_to projects_path(org_slug: @current_org.slug), notice: "Create a Project to see its test runs."
    end
  end

  def index
    session[:last_test_runs_project_ids] = last_test_runs_project_ids.merge(@current_org.id.to_s => @project.id)
    view = TestRunsView.new(project: @project)
    render inertia: "TestRuns/Index", props: { test_runs: -> { view.to_h(view.runs) } }
  end

  def show
    view = TestRunsView.new(project: @project)
    # The start of the run goes in the URL, so that each refresh reads only the time of the run.
    if !at && (run = view.run(params[:run_id]))
      return redirect_to project_test_run_path(@project, run.id, org_slug: @current_org.slug, at: run.started_at.utc.iso8601(3))
    end

    render inertia: "TestRuns/Show", props: {
      test_run: -> {
        run = view.run(params[:run_id], at: at) if at
        { project: view.to_h([])[:project], event_store: view.event_store, run_id: params[:run_id], run: run&.to_h }
      },
      other_runs: InertiaRails.defer { TestRunsView.new(project: @project).runs.map { |other| other.summary.slice(:id, :started_at) } },
    }
  end

  private

  # The switch to another Organization opens start, so it goes on to a page that each member has.
  def require_access
    return if @current_org.test_runs_open_to?(current_user)
    raise ActiveRecord::RecordNotFound unless action_name == "start"

    redirect_to "/#{@current_org.slug}/issues"
  end

  def at
    Time.iso8601(params[:at].to_s)
  rescue ArgumentError
    nil
  end

  def set_project
    @project = @current_org.projects.find_by!(slug: params[:project_slug])
  end

  def last_test_runs_project_ids
    session[:last_test_runs_project_ids] || {}
  end
end
