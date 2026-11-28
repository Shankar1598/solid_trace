# frozen_string_literal: true

# The Factory memory page (Coding agents navigation): the memory files that
# the Runs of the Organization's Projects keep for their later Runs, with a
# Project filter and the made MEMORY.md of the filtered Project, and the
# page of one file with its history. Each member reads, adds, changes and
# deletes them. Each call goes to the Dispatcher's memory API with Console's
# factory token for the signed-in user, so the Dispatcher checks the member.
# With no Dispatcher URL, each action is 404. Someone outside the
# Organization, and a Project of another Organization, get 404 with no call.
class FactoryMemoryController < ApplicationController
  layout "dashboard"

  # The Dispatcher's statuses for a write that it refuses: a name or text
  # that is not valid (400), a name that exists (409), and a Project with no
  # Factory settings or with 200 files (422). The form shows its text.
  FORM_ERRORS = [ 400, 409, 422 ].freeze

  # A file's URL ends in .md, which Rails would take as the format of a
  # browser's request. Each answer is a page or a redirect.
  before_action { request.format = :html }
  before_action :set_current_org
  before_action { raise ActiveRecord::RecordNotFound unless Dispatcher.on? }
  before_action :set_project, except: :index

  def index
    project = @current_org.projects.where(agent: false).find_by!(slug: params[:project]) if params[:project].present?
    answer = dispatcher(:get, project ? "/memory?#{{ project: project.slug }.to_query}" : "/memory")
    render inertia: "FactoryMemory/Index", props: { factory_memory: {
      projects: projects, filter: project&.slug, files: answer["files"] || [], index: answer["index"],
      error: answer["error"], create_path: factory_memory_path(org_slug: @current_org.slug),
    } }
  end

  # One file: its current version (null after a delete) and each version
  # with its text, newest first. version is the version that the URL opens.
  # 404 for a name that the Project never had.
  def show
    answer = dispatcher(:get, memory_path(params[:name]))
    raise ActiveRecord::RecordNotFound if answer["status"] == 404

    render inertia: "FactoryMemory/Show", props: { memory_file: {
      project: { name: @project.name, slug: @project.slug }, name: params[:name],
      current: answer["current"], history: answer["history"] || [], error: answer["error"],
      version: params[:version].to_s.match?(/\A[1-9]\d{0,8}\z/) ? params[:version].to_i : nil,
      list_path: factory_memory_path(org_slug: @current_org.slug, project: @project.slug),
      path: file_path(params[:name]),
    } }
  end

  def create
    name = params[:name].to_s
    write(factory_memory_path(org_slug: @current_org.slug, project: @project.slug), "Added #{name}.", file_path(name)) do
      [ :post, memory_path, { name: name, text: params[:text].to_s } ]
    end
  end

  def update
    write(file_path(params[:name]), "Saved #{params[:name]}.") { [ :put, memory_path(params[:name]), { text: params[:text].to_s } ] }
  end

  def destroy
    write(file_path(params[:name]), "Deleted #{params[:name]}. Its history stays.",
      factory_memory_path(org_slug: @current_org.slug, project: @project.slug)) { [ :delete, memory_path(params[:name]), nil ] }
  end

  private

  def set_project
    @project = @current_org.projects.where(agent: false).find_by!(slug: params[:project])
  end

  def projects
    @current_org.projects.where(agent: false).order(:name).map { |p| { name: p.name, slug: p.slug } }
  end

  def memory_path(name = nil)
    "/projects/#{ERB::Util.url_encode(@project.slug)}/memory#{"/#{ERB::Util.url_encode(name)}" if name}"
  end

  def file_path(name)
    factory_memory_file_path(org_slug: @current_org.slug, project: @project.slug, name: name)
  end

  # A read: the Dispatcher's answer, or { "error", "status" } when it
  # refuses or does not answer, for the page to show.
  def dispatcher(method, path)
    Dispatcher.new(user: current_user, organization: @current_org).request(method, "/api/v1#{path}")
  rescue Dispatcher::Refused => e
    { "error" => FactorySettings.message(e), "status" => e.status }
  rescue Dispatcher::Unavailable => e
    { "error" => e.message }
  end

  # A write from the block's [method, path, body]. It goes to done, or back
  # to back with the Dispatcher's refusal as the form's error, so that the
  # person keeps their text.
  def write(back, notice, done = back)
    method, path, body = yield
    Dispatcher.new(user: current_user, organization: @current_org).request(method, "/api/v1#{path}", body: body)
    redirect_to done, notice: notice
  rescue Dispatcher::Refused => e
    raise ActiveRecord::RecordNotFound if e.status == 404 && method != :post

    if FORM_ERRORS.include?(e.status)
      redirect_to back, inertia: { errors: { memory: FactorySettings.message(e) } }
    else
      redirect_to back, alert: "The Dispatcher did not save the Factory memory: #{e.message}"
    end
  rescue Dispatcher::Unavailable => e
    redirect_to back, alert: "The Dispatcher did not save the Factory memory: #{e.message}"
  end
end
