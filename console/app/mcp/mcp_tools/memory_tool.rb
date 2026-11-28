# frozen_string_literal: true

module McpTools
  # What the Factory memory tools share: the Dispatcher's memory API, which
  # keeps the Factory memory of each Project, called as the user with
  # Console's factory token. The Dispatcher checks that the user is a member
  # of the Organization, and its refusals (no Factory settings, a file at
  # the limits, a name that is not valid) come back as tool errors. The
  # tools exist only while the Factory is on.
  module MemoryTool
    NAME = {
      type: "string",
      description: "The file's name, such as testing.md: one plain file name of at most 64 bytes, that ends in .md, " \
                   "of letters, digits, spaces and . _ -. It is never MEMORY.md, which the Dispatcher makes from the files. " \
                   "list_memories lists the names.",
    }.freeze
    TEXT = {
      type: "string",
      description: "The file's whole text, at most 64 KiB. Claude Code reads the frontmatter's name and description, " \
                   "or else the first line, for the file's line in MEMORY.md.",
    }.freeze

    def self.included(tool)
      tool.needs_factory!
    end

    private

    # A call to the Dispatcher's API: the parsed answer, or a tool error
    # with what the Dispatcher said.
    def dispatcher(method, path, body: nil)
      Dispatcher.new(user: user, organization: organization).request(method, "/api/v1#{path}", body: body)
    rescue Dispatcher::Refused, Dispatcher::Unavailable => e
      raise ToolError, e.message
    end

    def memory_path(name = nil)
      "/projects/#{ERB::Util.url_encode(project.slug)}/memory#{"/#{ERB::Util.url_encode(name)}" if name}"
    end

    def file_name
      arguments[:name].to_s
    end

    # What the Dispatcher answers for one file (its current version and its
    # history), ending with the link to the file's page.
    def memory_answer(answer)
      json(answer, link: links.memory_file(organization, project.slug, file_name))
    end
  end
end
