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

    # A call to the Dispatcher's API: the parsed answer. It raises what the
    # Dispatcher raises (Dispatcher::Refused, Dispatcher::Unavailable).
    def dispatcher_call(method, path, body: nil)
      Dispatcher.new(user: user, organization: organization).request(method, "/api/v1#{path}", body: body)
    end

    # The same call, with a tool error in place of what the Dispatcher
    # raises, with what the Dispatcher said.
    def dispatcher_answer(method, path, body: nil)
      dispatcher_call(method, path, body: body)
    rescue Dispatcher::Refused, Dispatcher::Unavailable => e
      raise ToolError, e.message
    end

    # The rows of a Dispatcher's list (files, or versions), each with a
    # link to its file's page. With version, the link opens the row's version.
    def with_memory_links(rows, version: false)
      Array(rows).map do |row|
        row.merge("link" => links.memory_file(organization, row["project"], row["name"], version: (row["version"] if version)))
      end
    end

    def memory_path(name = nil)
      "/projects/#{ERB::Util.url_encode(project.slug)}/memory#{"/#{ERB::Util.url_encode(name)}" if name}"
    end

    def file_name
      arguments[:name].to_s
    end

    # What the Dispatcher answers for one file (its current version and its
    # history), ending with the link to the file's page.
    def memory_answer(file_and_history)
      json(file_and_history, link: links.memory_file(organization, project.slug, file_name))
    end
  end
end
