# frozen_string_literal: true

require "test_helper"

class McpDocsTest < ActiveSupport::TestCase
  test "docs/mcp.md › Tools lists each tool of the MCP server, and only those" do
    tools_section = Rails.root.join("../docs/mcp.md").read[/^## Tools\n(.*?)^## /m, 1]
    listed = tools_section.scan(/^- ((?:`[a-z_]+`(?:, )?)+)/).flatten.flat_map { |line| line.scan(/[a-z_]+/) }
    names = McpServer::TOOLS.map(&:name_value)

    assert_empty names - listed, "MCP tools that docs/mcp.md › Tools does not list: add a line for each"
    assert_empty listed - names, "names in docs/mcp.md › Tools that are not MCP tools"
  end
end
