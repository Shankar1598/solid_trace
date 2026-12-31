# Test runs

A Project's **Test runs** pages show the runs of a test suite that sends its results as Logs: a list of the runs of the last 14 days, and a page for one run with its failed cases, its parts and its suites. Console reads the Logs of the Project. There is no other API. Over [MCP](mcp.md), `list_test_runs` and `get_test_run` answer the same.

A test run is not a [Run](factory.md) of the factory.

## Who can open the pages

At the start, nobody can. An Organization admin gives access over [MCP](mcp.md) with `update_setting`: the key is `organization.test_runs_access`, and the value is the list of the emails of the members who can open the pages, or `["all"]` for each member. The value replaces the whole list, and an empty list closes the pages again. `list_settings` with the key reads it. Console has no page for this setting.

A person with no access has no **Test runs** entry in the sidebar, gets 404 for the pages, and is refused by `list_test_runs` and `get_test_run`. The Logs of the test runs stay open to each member on the Logs page.

## The Logs to send

Each Log of a test run has these Attributes:

| Attribute | Holds |
| --- | --- |
| `run_id` | The test run's id, as text, such as `nightly-0412`. Use a new id for each run. |
| `batch` | The part of the run, as text: `"0"`, `"1"` and so on. Start at `"0"`: a run that starts at `"1"` shows part 0 as one that did not come. A run with one machine has one part. |
| `refs` | What is tested, as text, such as `web main@1a2b3c,api main@4d5e6f`. |

A test event is a Log with an `event` Attribute too:

| `event` | Send it | Its Attributes |
| --- | --- | --- |
| `batch_started` | when the tests of a part start | `planned`: the number of cases of this part |
| `test_result` | when a case ends | `status` (`passed`, `failed`, `flaky` or `skipped`), `case_id`, `title`, `spec`, `duration_seconds`, `attempts`, and for a failed attempt `error`, `screenshot` and `video` |
| `batch_error` | for an error outside a case, such as a spec that does not load | `error` |
| `batch_ended` | when the part ends, also when its tests did not start | `status` (`passed`, `failed`, `timedout`, `interrupted`, `no_cases`, `not_started` or `stopped`), `planned`, and `not_run`: the number of cases that did not run |

`screenshot` and `video` are links to files that you keep. Console opens only `http` and `https` links. The page of a run loads each screenshot from its link in the browser of the person who reads it, so a file behind a sign-in shows only when that browser is signed in there. The link to open it in a new tab is always there. So the server of the link sees the address of each reader: send Logs only from programs that you trust.

A **suite** is the cases of one `spec` in one part. For a table of what was tested, write each item of `refs` as a name, a branch and a commit: `web main@1a2b3c` or `web main 1a2b3c`.

The other Logs of the run, such as the Logs of the apps under test, have `run_id` and `batch` with no `event`. They show on the Logs page, and they show that a part is at work.

For one case of one part, `spec` and `title` together are its name. The last line of a case stays, so a line that comes two times does no harm.

```json
{"run_id": "nightly-0412", "batch": "0", "refs": "web main@1a2b3c", "event": "test_result", "level": "info",
 "status": "passed", "case_id": "CART-1", "spec": "cart.spec.ts", "title": "adds an item", "duration_seconds": 4, "attempts": 1,
 "message": "PASSED CART-1 adds an item"}
```

## The state of a run

Console uses the first state that applies:

1. **Not complete**: a part did not come, ended with another status than `passed` or `failed`, ended as `failed` with no failed case, has a `batch_error`, has cases with no result, has no `batch_started`, has no case, or sent no Log for 60 minutes.
2. **Running**: a part has not ended.
3. **Failed**: a case failed, and all parts ended.
4. **Passed**: each part started and ended with status `passed`, has at least one case, and has a result for each planned case.

A silent part comes back when it sends a Log again.

## What Console cannot know

One Query returns at most 10,000 rows. A run with more different result lines is not in the list, and its page says so.

The Logs do not say how many parts a run has. A part is known when its first Log comes. A part with a number below the highest one that came shows as not seen, and makes the run Not complete when no other part works. A last part that never sends a Log is not seen at all: a run of five parts whose fifth machine does not start can show as Passed. Send a `batch_ended` with status `not_started` from whatever starts your tests, so that the part shows.

The Logs also do not say how many cases a suite has. The suite of a part's newest result shows as at work until a result of another suite comes or the part ends, and the cases with no result yet are one block.

## Pages

The page of a run shows its counts, the failed and the flaky cases with their screenshots, the progress of each part, the suites of each part, and what was tested. A click on a case opens its screenshot and its error, and the arrow keys go to the next case. The button **Copy … failed and flaky suites** copies the `spec` of each suite with a failed or a flaky case, with a space between them. A `spec` that is not a plain path (letters, digits and `_ - . / @ +`) is left out, because the text goes in a command. Give them to the command or the pipeline that starts your tests.

The pages refresh by themselves while a part works, as the Runs board does. The page of a run reads 24 hours from the start of the run.
