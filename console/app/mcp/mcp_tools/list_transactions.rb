# frozen_string_literal: true

module McpTools
  # A Project's Transactions by name, as its Performance page lists them.
  class ListTransactions < Base
    # The range argument of the Performance tools, whose default is a day.
    PERFORMANCE_RANGE = {
      type: "string",
      description: "How far back from now to read: a whole number of m, h or d, such as 1h, 24h or 7d. " \
                   "24h when neither range nor from and to is given.",
    }.freeze
    ENVIRONMENT = { type: "string", description: "The environment to read, such as production. Every one when left out." }.freeze
    DEFAULT_LIMIT = 50
    # EventStore answers at most 1000 Transaction names (maxTransactionNames
    # in event_store/storage/spans_performance.go), and does not say that it
    # cut them. So 1000 names can be more.
    MOST = 1000
    COLUMNS = %i[name label sampled throughput_per_minute p50_us p95_us p99_us error_rate time_consumed_us previous change].freeze

    description <<~TEXT.squish
      Lists a Project's Transactions, the requests and jobs its Sentry SDKs traced, one row per Transaction name,
      the most time consuming first, over a range, at most limit rows, and links to its Performance page.
      transactions is a table: columns, each with its name, and rows, one for each Transaction name, with a cell for
      each column in that order. A column with no value in any row is left out.
      #{Table::CUT}; the name stays whole, for get_transaction.
      total is the count of Transaction names in the range, at most #{MOST}: #{MOST} means #{MOST} or more.
      more is true when the limit left some out, and when total is #{MOST}.
      The columns are name, label, sampled, how many requests were stored; throughput_per_minute, an estimate that counts each
      sampled request as 1 / its sample rate; p50_us, p95_us and p99_us of the sampled durations in microseconds;
      error_rate, the weighted share of requests whose status was sent and isn't ok;
      and time_consumed_us, the weighted sum of their durations, an estimate too.
      previous has the same numbers for the period of the same length before the range, null when none was sampled,
      and change each number's change from it: a share of the previous number (0.5 is 50% more, null from 0),
      and the error rate's difference.
      Transactions named by their raw URL are one row, <unparameterised>, labelled Unparameterised.
      environments lists the range's environments. get_transaction breaks one name down.
    TEXT
    read_only!
    reads_one_project!
    takes_project
    argument :range, PERFORMANCE_RANGE
    argument :from, FROM
    argument :to, TO
    argument :environment, ENVIRONMENT
    argument :limit, { type: "integer", minimum: 1, maximum: MOST, description: "The most Transaction names in the rows, #{DEFAULT_LIMIT} when left out." }

    def run
      view = TransactionsView.new(project: project, range: performance_range, environment: arguments[:environment])
      answer = view.to_h
      raise ToolError, "#{view.event_store[:error]}. Try again shortly." unless view.event_store[:available]

      transactions = answer[:transactions]
      limit = arguments[:limit] || DEFAULT_LIMIT
      answer = answer.merge(transactions: Table.of(transactions.first(limit), COLUMNS, whole: %i[name]),
        total: transactions.size, more: transactions.size > limit || transactions.size >= MOST)
      json(answer, link: links.performance(project, range: performance_range, environment: view.environment))
    end

    private

    def performance_range
      @performance_range ||= TransactionsView.range(range: arguments[:range], from: arguments[:from], to: arguments[:to])
    end
  end
end
