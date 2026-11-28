# frozen_string_literal: true

module McpTools
  # One Factory memory file with its history, as its page shows it.
  class GetMemory < Base
    include MemoryTool

    description <<~TEXT.squish
      Reads one file of a Project's Factory memory, as its page shows it. current is the file as it is now, with its
      text (null after a delete); history lists each version, newest first, with its text, its hash, its writer (a Run
      or a person), when it was written, the version that it started from, and deleted for a delete. A deleted file
      keeps its history. list_memories lists the files.
    TEXT
    read_only!
    takes_project
    argument :name, MemoryTool::NAME, required: true

    def run
      memory_answer(dispatcher(:get, memory_path(file_name)))
    end
  end
end
