# frozen_string_literal: true

class FactoryMemoryController < ApplicationController
  layout "dashboard"

  # A file's URL ends in .md, which Rails would take as the format of a
  # browser's request. Each answer is a page or a redirect.
  before_action { request.format = :html }
  before_action :set_current_org
  before_action { raise ActiveRecord::RecordNotFound unless Dispatcher.on?(@current_org) }
  before_action :set_project, except: :index

  def index
    project = @current_org.factory_projects.find_by!(slug: params[:project]) if params[:project].present?
    read = FactoryMemory::Result.of { memory.list(project: project&.slug) }
    files = Array(read.answer&.dig("files"))
    render inertia: "FactoryMemory/Index", props: { factory_memory: {
      projects: @current_org.factory_project_choices, filter: project&.slug, index: read.answer&.dig("index"),
      error: read.error, files: files.map { |f| f.merge("path" => file_path(f["name"], project: f["project"])) },
      list_path: list_path,
    } }
  end

  def show
    read = FactoryMemory::Result.of { memory.file(@project.slug, params[:name]) }
    raise ActiveRecord::RecordNotFound if read.status == 404

    history = Array(read.answer&.dig("history")).map { |v| v.merge("path" => file_path(params[:name], version: v["version"])) }
    render inertia: "FactoryMemory/Show", props: { memory_file: {
      project: { name: @project.name, slug: @project.slug }, name: params[:name],
      current: read.answer&.dig("current"), history: history, older_versions: read.answer&.dig("older_versions") == true,
      error: read.error, version: version_param(:version),
      list_path: list_path, project_list_path: list_path(project: @project.slug), path: file_path(params[:name]),
    } }
  end

  def create
    name = params[:name].to_s
    write(back: list_path(project: @project.slug), notice: "Added #{name}.") do
      memory.create(@project.slug, name: name, text: params[:text].to_s)
      file_path(name)
    end
  end

  def update
    write(back: file_path(params[:name]), notice: "Saved #{params[:name]}.") do
      memory.update(@project.slug, params[:name], text: params[:text].to_s, base_version: version_param(:base_version))
      file_path(params[:name])
    end
  end

  def destroy
    write(back: file_path(params[:name]), form: false, notice: "Deleted #{params[:name]}. Its history stays.") do
      memory.delete(@project.slug, params[:name])
      list_path(project: @project.slug)
    end
  end

  private

  def set_project
    @project = @current_org.factory_projects.find_by!(slug: params[:project])
  end

  def memory
    @memory ||= FactoryMemory.new(user: current_user, organization: @current_org)
  end

  def list_path(project: nil)
    factory_memory_path(org_slug: @current_org.slug, project: project)
  end

  def file_path(name, project: @project.slug, version: nil)
    factory_memory_file_path(org_slug: @current_org.slug, project: project, name: name, version: version)
  end

  def version_param(key)
    params[key].to_s.match?(/\A[1-9]\d{0,8}\z/) ? params[key].to_i : nil
  end

  def write(back:, notice:, form: true)
    redirect_to yield, notice: notice
  rescue Dispatcher::Refused, Dispatcher::Unavailable => e
    why = if e.is_a?(Dispatcher::Refused) && e.status < 500
      FactorySettings.message(e)
    else
      "The Dispatcher did not save the Factory memory: #{e.message}"
    end
    form ? redirect_to(back, inertia: { errors: { memory: why } }) : redirect_to(back, alert: why)
  end
end
