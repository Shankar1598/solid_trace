# frozen_string_literal: true

module McpTools
  # A new version of a Factory memory file, as the Factory memory page's
  # edit makes.
  class UpdateMemory < Base
    include MemoryTool

    description <<~TEXT.squish
      Changes the text of a file of a Project's Factory memory. The owner of the token is the writer.
      The change applies at once: the next Execution of any Run of the Project starts with the new text.
      The change is a new version, and the history keeps the older versions.
      A save clears the two_writers mark of the file.
      The answer is the file, as get_memory gives it.
      The tool refuses a file that is not current: create_memory adds a file. It also refuses a text that is not valid.
    TEXT
    writes!
    needs_factory!
    takes_project
    argument :name, MemoryTool::NAME, required: true
    argument :text, MemoryTool::TEXT, required: true

    def run
      memory_answer(dispatcher_answer { |memory| memory.update(project.slug, file_name, text: arguments[:text].to_s) })
    end
  end
end
