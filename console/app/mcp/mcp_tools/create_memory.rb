# frozen_string_literal: true

module McpTools
  # A new Factory memory file, as the Factory memory page's Add does.
  class CreateMemory < Base
    include MemoryTool

    description <<~TEXT.squish
      Adds a file to a Project's Factory memory. The owner of the token is the writer.
      The change applies at once: the next Execution of any Run of the Project starts with the file.
      The answer is the file, as get_memory gives it, with the owner of the token as the writer of its first version.
      The tool refuses a Project that has no Factory settings.
      The tool refuses a name that exists: update_memory changes that file.
      The tool refuses a Project that has 200 files, and a name or text that is not valid.
    TEXT
    writes!
    needs_factory!
    takes_project
    argument :name, MemoryTool::NAME, required: true
    argument :text, MemoryTool::TEXT, required: true

    def run
      memory_answer(dispatcher_answer { |memory| memory.create(project.slug, name: file_name, text: arguments[:text].to_s) })
    end
  end
end
