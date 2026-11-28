# frozen_string_literal: true

# Console's calls to the Dispatcher's memory API (the Factory memory of the
# Organization's Projects, in the shapes of cli/dispatcherapi: MemoryList,
# Memory, MemoryVersion), as the user, for the Factory memory page, the Run
# page and the MCP memory tools. Each call gives the parsed answer and
# raises what Dispatcher raises (Dispatcher::Refused, Dispatcher::Unavailable).
# project is a Project's slug.
class FactoryMemory
  # The answer of a read, or why the Dispatcher did not give it: error is
  # the text for the page, and status the Dispatcher's HTTP status (nil
  # when it did not answer).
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

  # The current files of the Organization's Factory Projects, or of one
  # Project with its made MEMORY.md (index). The Dispatcher keeps the
  # files of a Project that SolidTrace deleted, because its Factory
  # settings stay, also when a new Project takes the slug. So only a file
  # whose Project id is a current Factory Project's is listed, with that
  # Project's slug.
  def list(project: nil)
    answer = call(:get, project ? "/memory?#{{ project: project }.to_query}" : "/memory")
    slugs = @organization.factory_projects.to_h { |p| [ p.id.to_s, p.slug ] }
    files = Array(answer["files"]).filter_map do |file|
      slug = slugs[file["project_id"].to_s]
      file.merge("project" => slug) if slug
    end
    answer.merge("files" => files)
  end

  # One file: its current version (nil after a delete) and its history.
  def file(project, name)
    call(:get, path(project, name))
  end

  def create(project, name:, text:)
    call(:post, path(project), body: { name: name, text: text })
  end

  # A new version. With base_version, the Dispatcher refuses (409) a file
  # whose current version is another one.
  def update(project, name, text:, base_version: nil)
    call(:put, path(project, name), body: { text: text, base_version: base_version }.compact)
  end

  def delete(project, name)
    call(:delete, path(project, name))
  end

  # The versions of the Factory memory that the Run wrote, oldest first,
  # with no text. A Run that the Dispatcher does not have wrote none. The
  # call has the short limits (Dispatcher::SHORT): the Run page and
  # get_run show the Run also when the Dispatcher does not answer.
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
