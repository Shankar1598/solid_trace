# frozen_string_literal: true

module McpTools
  # Lists an Organization's Issues, a page at a time, filtered and sorted as
  # its Issues page does (IssueList).
  class ListIssues < Base
    include IssueTool

    # The columns of an Issue's row. get_issue gives the others.
    COLUMNS = %i[project number title culprit status events_count first_seen_at last_seen_at assignee].freeze

    description "Lists the Organization's Issues, #{IssueList::PER_PAGE} a page, the most recently seen first, as its Issues page does. " \
                "issues is a table: columns, each with its name, and rows, one for each Issue, with a cell for each column in that order. " \
                "The columns are its Project and number, which get_issue takes, its title, culprit, status, events_count, " \
                "first_seen_at, last_seen_at and assignee (a name). A column with no value in any row is left out. " \
                "#{Table::CUT}; the project stays whole. " \
                "total_count is the count of Issues on all pages, and total_pages the count of pages. " \
                "Narrow the list by project, status and text in the title."
    read_only!
    reads_one_project!
    takes_organization
    argument :project, { type: "string", description: "Only this Project's Issues, by slug. Every Project's when left out. list_projects lists them." }
    argument :status, { type: "string", enum: [ *Issue.statuses.keys, "all" ], description: "Only Issues with this status. all when left out." }
    argument :query, { type: "string", description: "Only Issues whose title holds this text." }
    argument :sort, {
      type: "string",
      enum: IssueList::SORTS.keys,
      description: "last_seen, the default, lists the Issues seen most recently first; first_seen lists the newest Issues first.",
    }
    argument :page, { type: "integer", minimum: 1, description: "The page to give, from 1. 1 when left out." }

    def run
      filters = { status: arguments[:status], query: arguments[:query].presence, sort: arguments[:sort] }
      # A token with a Project limit lists only that Project's Issues.
      filters[:project_id] = (arguments.key?(:project) ? project : limited_project)&.id
      list = IssueList.new(organization, page: arguments[:page], **filters)

      json({
        organization: organization.slug,
        issues: Table.of(list.issues.map { |issue| issue_json(issue).merge(assignee: issue.assignee&.user&.name) }, COLUMNS, whole: %i[project]),
        page: list.page,
        total_pages: list.total_pages,
        total_count: list.total_count,
      }, link: links.issues(organization, **filters, range: "all", page: (list.page if list.page > 1)))
    end
  end
end
