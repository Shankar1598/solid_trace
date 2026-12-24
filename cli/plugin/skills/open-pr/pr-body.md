# The title and the body of the PR

`open-pr` step 6 and `update-pr` read this file. Write the body from what `solidtrace review record finish` printed: the tickets, the acceptance criteria, the changes, the findings that are not fixed, the counts and the decisions. `$dir/record.json` has the full texts.

Write the title and the body with three skills. The Skill tool runs none of them, so read each file and follow it:

- **`wait-what`** sets the words: write the body as the re-pitch that it asks for, to a reviewer who did not see this work. Its file is the first that exists of `"$(git rev-parse --show-toplevel)/.claude/skills/wait-what/SKILL.md"`, `~/.claude/skills/wait-what/SKILL.md` and the folder `wait-what` next to `open-pr` in this plugin.
- **pstack's `technical-writing`** sets the form. It is `skills/technical-writing/SKILL.md` in the pstack folder that `solidtrace-pstack` gives.
- **pstack's `unslop`** cleans the text last. When the title and the body are written, check them against each of its rules, and rewrite each line that breaks one. It is `skills/unslop/SKILL.md` in the same folder.

Where they differ on the words, `wait-what` wins. The names of the code, and the words that the project's glossary or `CLAUDE.md` sets, stay as they are. With no pstack, follow `wait-what` only. The setup script of the plugin installs pstack.

In every section, do not quote the person's messages from the sessions: they are private, and can hold host names or secrets. Say what they asked for or decided in your own short words.

## The form

The title is one line that says what the change does. The body is a briefing that a reviewer reads in about a minute, in at most 60 lines: `record finish` refuses a longer body. When the work started from tracker tickets, the body starts with one line that links each ticket and its project: `Tickets: [ACME-12](<url>) (project [Reports](<url>))`, with the plain id for a ticket with no link. Then it has the six sections of pstack's Opening a PR, as `##` headings, in this order. Leave out a section with nothing in it.

- **`## Why`**: the goal, in two to four sentences. The reviewer did not see this work, and may not know this part of the product. So say what the user sees, how it worked before, what went wrong, and what this PR makes possible. For example, "A Dashboard chart reads its Logs from the Project of its Section. In a Section with no Project, the chart showed no data." Write it also when the fact is only in a commit message.
- **`## What changed`**: one bullet for each change that a user or an operator sees. A review fix that changes what a user sees is part of its change. Start the bullet with its point, for example "Review records move into Agent sessions." Name the routes, the limits, the fallbacks and the code as the code names them. When the change removes or changes code that more than one caller uses, say what it did and what it does now for each caller. In the bullet of each change, name the file or function that a reviewer reads first, and why: two to four in the whole section. End with one line that names the files that a reviewer can skim, and why: generated files, lockfiles, test data, files renamed with no change (`R100` in `git diff --name-status -M <base>...HEAD`), and code that only moved.
- **`## Scope`**: what this PR leaves out. Each part of the work that it does not do, each decision that is a follow-up, each acceptance criterion that is `moved` with the id of its decision, and each deferred finding of type **Test** or **Code quality** with why.
- **`## Tradeoffs`**: only the rejected options that a reviewer would otherwise ask about. Each item gives the choice, the rejected option and why, with the id of the decision, for example "(D19)", or the review that suggested the option. Take them from the decisions, and from the disputed findings and those that the person ignored, whose suggestion is the rejected option.
- **`## Blast Radius`**: what the change can break outside the diff, and what the reviewer must know before the merge. One bullet for each label below that has content, in this order, with the label in bold:
  - **Undo.** "A revert is enough", or "One-way" with the cause, for example a migration, a changed stored format or a message sent to people, and how to undo it.
  - **Deploy steps.** Each step that an operator must do, in order.
  - **Reach.** The components and the users that the change reaches, whether it changes the default path or only an opt-in path, and what fails when it is wrong.
  - **Safe because.** The one fact that makes the change safe, and the test or check that proved it, or "Unproven".
  - **Your decision.** Each open finding, each `not_proved` acceptance criterion, and each risk that the person must accept, with why.
  - **Deferred.** Each deferred finding of type **Bug**, **Spec**, **Security**, **HA and infrastructure** or **Acceptance**, with why.
- **`## Verification`**: what proves each claim, in this order:
  1. One line says how the live check ran: where, on which data, and whether before or after the last changes, with the link of the video of the whole journey when there is one. With no live check, it says so. When a CI run of a commit of this branch finished, give its result and its link.
  2. One table with a row for each claim: first each acceptance criterion, in the ticket's order, then each other claim, in the order of What changed. A behavior that changed and that no test and no live check covers gets its row too.

     ```markdown
     | Claim | Test | Failed without the fix | Live | Files |
     |---|---|---|---|---|
     | AC1: The list shows each name, and never the value | `TestTheListShowsNoValue` | yes | the flow's `list` | [Text: the flow](https://console.example.com/acme/artifacts/7c1d2e3f-4a5b-4c6d-8e9f-0a1b2c3d4e5f) |
     | AC2 (not checked): A Member cannot set a secret | none | | no | |
     | A Run with a missing secret fails at its start | `TestAMissingSecretFailsTheRun` | not seen | no | |
     ```

     Write the ticket's id before `AC1` when the PR has more than one ticket, and the status after the id when it is not `proved`. **Test** is the test that proves the claim, or `none`. **Failed without the fix** is `yes` when you saw the test fail without the fix, else `not seen`, and empty when Test is `none`. **Live** is what the live check showed for the claim, or `no`. **Files** has the links of the claim's Artifacts (below). Leave out a column whose cells are all empty, `no` or `not seen`. When the body is too long, give the criteria that one test proves one row.
  3. **Not checked:** each confirmation that was not given, each `not_checked` acceptance criterion with why, and each commit after the head of the last security review (`git log --no-merges --format='%h %s' <that head>..HEAD`), with its short hash and its subject, because no review saw it. Normally there is no such commit. A fix of the second security round is such a commit: name the findings that it fixes.
  4. One line on the full run: the suites that ran, with their totals, the suites that did not run, and each repair to test tools or test data.
  5. One line with the count of review runs, of their findings and of the fixed findings, then "The Review record has each finding, each fix and each Build decision." Step 8 of `open-pr` makes the words Review record a link.

Start the item of a finding with the word high when it is high, then its type, then the review that found it in parentheses, for example "High Security (final review): the mask misses the escaped form of a value." `record finish` gives the three. Leave out its id and the name of the step.

End the body with the line `SolidTrace Review record · round 1`. It tells the reviewer the round, and `update-pr` reads it. It is plain text, because Bitbucket shows an HTML comment as text. Write the body to `$dir/body.md`, without the title, which step 7 gives to the platform.

## The Artifacts

When the work made files that prove the PR, such as screenshots, videos or a report of a live check, upload them as [artifacts.md](artifacts.md) says, before you write the table. Put each link in the Files cell of the claim that its file proves.
