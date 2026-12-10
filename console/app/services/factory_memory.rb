# frozen_string_literal: true

class FactoryMemory
  Result = Data.define(:answer, :error, :status) do
    def self.of
      new(answer: yield, error: nil, status: nil)
    rescue Dispatcher::Refused => e
      new(answer: nil, error: FactorySettings.message(e), status: e.status)
    rescue Dispatcher::Unavailable => e
      new(answer: nil, error: e.message, status: nil)
    end
  end

  def initialize(user:, organization:)
    @user = user
    @organization = organization
    @dispatcher = Dispatcher.new(user: user, organization: organization)
  end

  def list(project: nil)
    answer = call(:get, project ? "/memory?#{{ project: project }.to_query}" : "/memory")
    slugs = @organization.factory_projects.to_h { |p| [ p.id.to_s, p.slug ] }
    files = Array(answer["files"]).filter_map do |file|
      slug = slugs[file["project_id"].to_s]
      file.merge("project" => slug) if slug
    end
    answer.merge("files" => files)
  end

  def file(project, name)
    call(:get, path(project, name))
  end

  def create(project, name:, text:)
    call(:post, path(project), body: { name: name, text: text })
  end

  def update(project, name, text:, base_version: nil)
    call(:put, path(project, name), body: { text: text, base_version: base_version }.compact)
  end

  def delete(project, name)
    call(:delete, path(project, name))
  end

  def run_versions(run_id)
    answer = Dispatcher.new(user: @user, organization: @organization, limits: Dispatcher::SHORT)
      .request(:get, "/api/v1/runs/#{ERB::Util.url_encode(run_id)}")
    Array(answer.is_a?(Hash) ? answer["memory"] : nil)
  rescue Dispatcher::Refused => e
    raise unless e.status == 404

    []
  end

  private

  def call(method, path, body: nil)
    @dispatcher.request(method, "/api/v1#{path}", body: body)
  end

  def path(project, name = nil)
    "/projects/#{ERB::Util.url_encode(project)}/memory#{"/#{ERB::Util.url_encode(name)}" if name}"
  end
end
