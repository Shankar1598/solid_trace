# frozen_string_literal: true

module McpTools
  # A delete of a Factory memory file, as the Factory memory page's delete
  # makes it.
  class DeleteMemory < Base
    include MemoryTool

    description <<~TEXT.squish
      Deletes a file of a Project's Factory memory, as you. It applies at once: no later Execution gets the file. The
      delete is a version of the file, so the history keeps the file and its text (get_memory reads it), and
      create_memory can add the name again. The answer is the file's history, with current null. It is refused when
      the file is not current.
    TEXT
    destructive!
    takes_project
    argument :name, MemoryTool::NAME, required: true

    def run
      memory_answer(dispatcher(:delete, memory_path(file_name)))
    end
  end
end
