# frozen_string_literal: true

module McpTools
  # The Factory memory of an Organization's Projects, as the Factory memory
  # page lists it.
  class ListMemories < Base
    include MemoryTool

    description <<~TEXT.squish
      Lists the Factory memory of an Organization: the memory files that the Runs of each Project keep for their later
      Runs, as the Factory memory page lists them. Each file has its Project, name, description, version, hash,
      added_at and added_by (the first version after its last delete), changed_at and changed_by, two_writers (true
      when two writers changed it from different versions, until a person saves it), and a link to its page. A writer
      is a Run (run_id and execution_id) or a person. The text is not in the list: get_memory reads it, with the
      history. With project, the answer also has index, the MEMORY.md that the Dispatcher makes from the Project's files.
      Each Project has at most 200 files. A Project needs Factory settings to have memory.
    TEXT
    read_only!
    takes_organization
    argument :project, { type: "string", description: "A Project's slug: only its files, and its made MEMORY.md. list_projects lists them." }

    def run
      slug = arguments[:project].present? ? project.slug : nil
      answer = dispatcher(:get, slug ? "/memory?#{{ project: slug }.to_query}" : "/memory")
      files = Array(answer["files"]).map do |file|
        file.merge("link" => links.memory_file(organization, file["project"], file["name"]))
      end
      json(answer.merge("files" => files), link: links.factory_memory(organization, project: slug))
    end
  end
end
