# frozen_string_literal: true

module McpTools
  module IssueTool
    extend ActiveSupport::Concern

    ISSUE = { type: "integer", description: "The Issue's number in its Project. list_issues lists them." }.freeze

    class_methods do
      def takes_issue
        takes_project
        argument :issue, ISSUE, required: true
      end
    end

    private

    def issue
      @issue ||= project.issues.includes(assignee: :user).find_by!(number: arguments[:issue])
    end

    def issue_json(issue)
      { project: issue.project.slug }
        .merge(IssueSerializer.new(issue).as_json.slice(:number, :title, :culprit, :status, :kind, :events_count, :first_seen_at, :last_seen_at))
        .merge(assignee: issue.assignee && person_json(issue.assignee.user))
    end

    def comment_json(comment)
      who = if comment.factory?
        { author: { name: Comment::FACTORY, run: links.run(comment.issue.project.organization, comment.run_id) } }
      else
        { user: person_json(comment.user) }
      end
      { id: comment.id, **who, body: comment.content.to_plain_text, created_at: comment.created_at.iso8601 }
    end

    def person_json(user)
      { name: user.name, email: user.email }
    end
  end
end
