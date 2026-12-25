# Check the acceptance criteria

`open-pr` step 3 reads this file when the work started from a ticket. A checker that did not build the change checks each criterion.

1. **Read each ticket again** with the tracker's MCP tools: its title, its link, its project and its acceptance criteria. With no such tool, use the text that the person gave. For a local file with the criteria, the `id` is its path and the `url` is `null`. Number the criteria `AC1`, `AC2` and on, in the ticket's order. A criterion keeps the id of an earlier acceptance run, and a new one gets the next free number.
2. **Spawn one checker** for all the tickets, with `isolation: "worktree"` and the `acceptance` line of `solidtrace review models`. Its prompt gives the full hash of HEAD, the diff command, each ticket with the id and the text of each criterion, and the evidence that the sessions name: the tests, the live checks and the Artifact links. Do not say which criteria you think pass. It ends with this line, with the full path: "Read `<the folder of open-pr>/acceptance.md`, and follow it."
3. **Record one acceptance run for each ticket**, as `code-review/findings.md` says in The acceptance run, with the checker's result for each criterion.
   - A `not_checked` criterion becomes `proved` only with a test or a live check that you ran yourself, named in `test` or `live`.
   - You cannot overrule a `not_proved` result.
   - A criterion that a decision of the person moved out of this work is `moved`.
4. **Fix each `not_proved` criterion** as `code-review/SKILL.md` › Report, then fix says. Then spawn the checker again on the failed criteria only, and record a new acceptance run with only those. When you cannot fix one, its decision is `ask`: ask the person about it in step 3.3. Unattended, it stays open.
