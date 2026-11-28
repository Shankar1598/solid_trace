# frozen_string_literal: true

module McpTools
  # A new version of a Factory memory file, as the Factory memory page's
  # edit makes.
  class UpdateMemory < Base
    include MemoryTool

    description <<~TEXT.squish
      Changes the text of a file of a Project's Factory memory, as you. It applies at once: the next Execution of any
      Run of the Project starts with it. The change is a new version, and the history keeps the older ones. Saving a
      file that has two_writers clears that mark. The answer is the file, as get_memory gives it. It is refused when
      the file is not current (create_memory adds a file) or for a text that is not valid.
    TEXT
    writes!
    takes_project
    argument :name, MemoryTool::NAME, required: true
    argument :text, MemoryTool::TEXT, required: true

    def run
      memory_answer(dispatcher(:put, memory_path(file_name), body: { text: arguments[:text].to_s }))
    end
  end
end
