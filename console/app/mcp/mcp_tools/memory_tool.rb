# frozen_string_literal: true

module McpTools
  module MemoryTool
    NAME = {
      type: "string",
      description: "The file's name, such as testing.md. It is one plain file name of at most 64 bytes, and it ends in .md. " \
                   "It has only letters, digits, spaces and . _ - in it. It is never MEMORY.md: the Dispatcher makes " \
                   "that file from the files. list_memories lists the names.",
    }.freeze
    TEXT = {
      type: "string",
      description: "The file's whole text, at most 64 KiB. For the file's line in MEMORY.md, Claude Code reads " \
                   "the name and description in the frontmatter, or else the first line.",
    }.freeze

    private

    def factory_memory
      @factory_memory ||= FactoryMemory.new(user: user, organization: organization)
    end

    def dispatcher_answer
      yield factory_memory
    rescue Dispatcher::Refused, Dispatcher::Unavailable => e
      raise ToolError, e.message
    end

    def with_memory_links(rows, version: false)
      Array(rows).map do |row|
        row.merge("link" => links.memory_file(organization, row["project"], row["name"], version: (row["version"] if version)))
      end
    end

    def file_name
      arguments[:name].to_s
    end

    def memory_answer(file_and_history)
      json(file_and_history, link: links.memory_file(organization, project.slug, file_name))
    end
  end
end
