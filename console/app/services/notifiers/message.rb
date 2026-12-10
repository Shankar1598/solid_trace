# frozen_string_literal: true

module Notifiers
  Message = Data.define(:title, :text, :fields, :lines, :link, :severity, :dedup_key, :action, :baseline_link,
    :link_text, :more) do
    def initialize(baseline_link: nil, link_text: "Open in the Logs explorer", more: 0, **rest)
      super(baseline_link: baseline_link, link_text: link_text, more: more, **rest)
    end

    def resolve?
      action == "resolve"
    end

    def listed_lines
      more.positive? ? [ *lines, more_line(more) ] : lines
    end

    def more_line(count)
      "and #{count} more"
    end
  end
end
