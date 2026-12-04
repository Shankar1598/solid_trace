# frozen_string_literal: true

module McpTools
  class QueryLanguageReference < Base
    DOC = Rails.root.join("app/mcp/docs/query-language.md")

    description "Answers the whole reference of the Query language query_logs, Charts and Monitors run: its stages, " \
                "operators, aggregates and functions, how Fields' types are matched, how a table is charted, and how to " \
                "write a Query that reads less."
    read_only!
    reads_one_project!

    def run
      text(DOC.read)
    end
  end
end
