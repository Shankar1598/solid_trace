# frozen_string_literal: true

module McpTools
  # A new Factory memory file, as the Factory memory page's Add does.
  class CreateMemory < Base
    include MemoryTool

    description <<~TEXT.squish
      Adds a file to a Project's Factory memory, as you. It applies at once: the next Execution of any Run of the
      Project starts with it. The answer is the file, as get_memory gives it, with you as the writer of its first
      version. It is refused when the Project has no Factory settings, when the file exists (update_memory changes
      it), at 200 files, or for a name or text that is not valid.
    TEXT
    writes!
    takes_project
    argument :name, MemoryTool::NAME, required: true
    argument :text, MemoryTool::TEXT, required: true

    def run
      memory_answer(dispatcher(:post, memory_path, body: { name: file_name, text: arguments[:text].to_s }))
    end
  end
end
