# frozen_string_literal: true

module McpTestHelper
  CONSOLE_URL = "http://console.test"

  class ToolAnswer
    LINK = "\nConsole: "

    attr_reader :text

    def initialize(result)
      @error = result[:isError]
      @text = result[:content].map { |content| content[:text] }.join("\n")
    end

    def error?
      @error
    end

    def body
      text.split(LINK).first
    end

    def json
      JSON.parse(body)
    end

    # The rows of the table at key (Table.of), each as a hash of its
    # columns' names. A column that the table left out reads as nil.
    def rows(key)
      table = json.fetch(key)
      names = table.fetch("columns").map { |column| column.fetch("name") }
      table.fetch("rows").map { |row| names.zip(row).to_h }
    end

    # The Console link the answer ends with, or nil.
    def link
      text.split(LINK, 2)[1]
    end
  end

  def call_tool(name, user:, **arguments)
    server = McpServer.build(user: user, request_url: CONSOLE_URL)
    response = server.handle({ jsonrpc: "2.0", id: 1, method: "tools/call", params: { name: name.to_s, arguments: arguments } })
    flunk "tools/call #{name} failed: #{response[:error].inspect}" if response[:error]

    ToolAnswer.new(response[:result])
  end

  def listed_tools(user: @user)
    server = McpServer.build(user: user, request_url: CONSOLE_URL)
    server.handle({ jsonrpc: "2.0", id: 1, method: "tools/list", params: {} })[:result][:tools]
  end

  def run_tool(tool, user:, **arguments)
    ToolAnswer.new(tool.call(server_context: { user: user, request_url: CONSOLE_URL }, **arguments).to_h)
  end
end
