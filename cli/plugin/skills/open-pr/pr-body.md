# The title and the body of the PR

Write them from what `solidtrace review record finish` printed. `$dir/record.json` has the full texts.

Read these three skills and follow them. The Skill tool does not run them:

- **`wait-what`**: write the body as the re-pitch that it asks for, to a reviewer who did not see this work. Use the first copy that exists: `.claude/skills/wait-what/SKILL.md` in the root of the repository, the same path in `~`, then the folder `wait-what` next to `open-pr`. Its words win over the other two.
- **`technical-writing`** and **`unslop`** of pstack: `skills/<name>/SKILL.md` in the folder that `solidtrace-pstack` gives. Check the finished title and body against each rule of `unslop`. With no pstack, use `wait-what` only.

Keep the names of the code, and the words of the project's glossary. Do not quote the person's messages, because they are private: say in your own words what they asked for or decided.

## The form

The title is one line that says what the change does. The body is a briefing that a reviewer reads in about a minute, in at most 60 lines. With tracker tickets, its first line is `Tickets: [ACME-12](<url>) (project [Reports](<url>))`, with the plain id for a ticket with no link. Then come these sections, in this order. Leave out an empty one.

- **`## Why`**: the goal, in two to four sentences. The reviewer may not know this part of the product, so say what the user sees, how it worked before, what went wrong, and what this PR makes possible. For example, "A Dashboard chart reads its Logs from the Project of its Section. In a Section with no Project, the chart showed no data."
- **`## What changed`**: one bullet for each change that a user or an operator sees, with its point first. A review fix is part of the change that it repairs. Name the routes, the limits, the fallbacks and the code as the code names them. When more than one caller uses the changed code, say what changes for each. In two to four of the bullets, name the file or function to read first, and why. End with one line on the files to skim, and why: generated files, lockfiles, test data, renamed files (`R100` in `git diff --name-status -M <base>...HEAD`), and moved code.
- **`## Scope`**: what this PR leaves out: work that is not done, follow-up decisions, `moved` criteria with the id of the decision, and deferred findings of type **Test** or **Code quality**, each with why.
- **`## Tradeoffs`**: only the rejected options that a reviewer would ask about: the choice, the rejected option, why, and its source, for example "(D19)" or the review that suggested it. The suggestion of a disputed or ignored finding is such an option.
- **`## Blast Radius`**: what the change can break outside the diff. One bullet for each of these labels that has content, in this order, with the label in bold:
  - **Undo.** "A revert is enough", or "One-way" with the cause, such as a migration, a changed stored format or a sent message, and how to undo it.
  - **Deploy steps.** What an operator must do, in order.
  - **Reach.** The components and the users that it reaches, if that is the default path or an opt-in path, and what fails when it is wrong.
  - **Safe because.** The one fact that makes it safe, and the test or check that proved it, or "Unproven".
  - **Your decision.** Each open finding, each `not_proved` criterion, and each risk that the person must accept, with why.
  - **Deferred.** Each deferred finding of another type than Test and Code quality, with why.
- **`## Verification`**: what proves each claim, in this order:
  1. How the live check ran: where, on which data, before or after the last changes, and the link of its video. With no live check, say so. Then the result and the link of a finished CI run of this branch.
  2. One table: a row for each acceptance criterion, in the ticket's order, then for each other claim, in the order of What changed. A changed behavior that nothing covers gets its row too.

     ```markdown
     | Claim | Test | Failed without the fix | Live | Files |
     |---|---|---|---|---|
     | AC1: The list shows each name, and never the value | `TestTheListShowsNoValue` | yes | the flow's `list` | [Text: the flow](https://console.example.com/acme/artifacts/7c1d2e3f-4a5b-4c6d-8e9f-0a1b2c3d4e5f) |
     | AC2 (not checked): A Member cannot set a secret | none | | no | |
     | A Run with a missing secret fails at its start | `TestAMissingSecretFailsTheRun` | not seen | no | |
     ```

     **Failed without the fix** is `yes` only when you saw it, else `not seen`. **Live** is what a live check or the acceptance checker's script showed, or `no`. **Files** has only links of Artifacts (below). Leave out a column whose cells are all empty, `no` or `not seen`. Give the status of a criterion that is not `proved`, and the ticket's id when there is more than one ticket. When the body is too long, give the criteria that one test proves one row.
  3. **Not checked:** each confirmation that was not given, each `not_checked` criterion with why, and each commit after the `head` of the last security review (`git log --no-merges --format='%h %s' <head>..HEAD`), because no review saw it. When such a commit fixes findings of the second security round, name them.
  4. One line on the full run: the suites that ran, with their totals, the suites that did not run, and each repair to test tools or test data.
  5. One line with the count of review runs, of their findings and of the fixed findings, then "The Review record has each finding, each fix and each Build decision."

Start the item of a finding with the word high when it is high, its type, and the review that found it, for example "High Security (final review): the mask misses the escaped form of a value." Leave out its id and the name of the step.

End the body with the plain line `SolidTrace Review record · round 1`, which `update-pr` reads.

## The Artifacts

When the work made files that prove the PR, such as screenshots, videos or a report of a live check, upload them as [artifacts.md](artifacts.md) says before you write the table.
