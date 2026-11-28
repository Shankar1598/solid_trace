# frozen_string_literal: true

module McpTools
  # The Factory memory of an Organization's Projects, as the Factory memory
  # page lists it.
  class ListMemories < Base
    include MemoryTool

    description <<~TEXT.squish
      Lists the Factory memory of an Organization. It is the memory files that the Runs of each Project keep for their later Runs. The Factory memory page lists them in the same way.
      Each file has these fields: Project, name, description, version, hash, added_at, added_by, changed_at, changed_by, two_writers and a link to its page.
      added_at and added_by tell the first version after the last delete of the file.
      two_writers is true when two writers changed the file from different versions. It stays true until a person saves the file.
      A writer is a Run (run_id and execution_id) or a person.
      The list has no text: get_memory reads the text, with the history.
      With project, the answer also has index. This is the MEMORY.md that the Dispatcher makes from the files of the Project.
      A Project has at most 200 files. A Project needs Factory settings to have memory.
    TEXT
    read_only!
    needs_factory!
    takes_organization
    argument :project, { type: "string", description: "A Project's slug: only its files, and its made MEMORY.md. list_projects lists them." }

    def run
      slug = arguments[:project].present? ? project.slug : nil
      answer = dispatcher_answer(:get, slug ? "/memory?#{{ project: slug }.to_query}" : "/memory")
      json(answer.merge("files" => with_memory_links(answer["files"])), link: links.factory_memory(organization, project: slug))
    end
  end
end
