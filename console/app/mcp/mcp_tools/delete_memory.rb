# frozen_string_literal: true

module McpTools
  # A delete of a Factory memory file, as the Factory memory page's delete
  # makes it.
  class DeleteMemory < Base
    include MemoryTool

    description <<~TEXT.squish
      Deletes a file of a Project's Factory memory. The owner of the token is the writer.
      The delete applies at once: no later Execution gets the file.
      The delete is a version of the file, so the history keeps the file and its text. get_memory reads them.
      create_memory can add the name again.
      The answer is the history of the file, with current null.
      The tool refuses a file that is not current.
    TEXT
    destructive!
    needs_factory!
    takes_project
    argument :name, MemoryTool::NAME, required: true

    def run
      memory_answer(dispatcher_answer { |memory| memory.delete(project.slug, file_name) })
    end
  end
end
