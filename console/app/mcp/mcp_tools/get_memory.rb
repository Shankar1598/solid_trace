# frozen_string_literal: true

module McpTools
  # One Factory memory file with its history, as its page shows it.
  class GetMemory < Base
    include MemoryTool

    description <<~TEXT.squish
      Reads one file of a Project's Factory memory, as its page shows it.
      current is the file as it is now, with its text. It is null after a delete.
      history lists the newest 100 versions, newest first. older_versions is true when the file has older versions, which the answer does not give.
      Each version has its text, hash, writer (a Run or a person), the time it was written, and the version that it started from.
      A deleted version has deleted. A deleted file keeps its history.
      list_memories lists the files.
    TEXT
    read_only!
    needs_factory!
    takes_project
    argument :name, MemoryTool::NAME, required: true

    def run
      memory_answer(dispatcher_answer { |memory| memory.file(project.slug, file_name) })
    end
  end
end
