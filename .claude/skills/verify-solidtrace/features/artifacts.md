# Artifacts

An agent that runs `open-pr` or `update-pr` uploads the screenshots, videos and Markdown text files of its checks with `solidtrace artifact add`, and the PR body links to each one. A member of the Organization clicks a link, signs in when it is necessary, and sees the image or plays the video in Console. A person who is not a member gets 404. EventStore keeps the bytes, in the `object_store` bucket under `evidence/` (the stored prefix keeps its earlier name), or under its `artifact_path` folder when there is no bucket. After the Agent Project's Artifact Retention (90 days by default), EventStore deletes the bytes, and the link shows when the file was deleted.

## Sub-features

- `artifact-upload`: `POST <ingest>/api/agent/v1/agent-sessions/<session id>/artifacts?caption=<text>` with a `sessions:write` token. The body is the file. 201 with `{id, url, content_type, byte_size}` for a new file, 200 and the same `id` for the same file in the same Agent session, 201 with `content_type: text/markdown` for a body that is no image or video and is UTF-8 with no NUL byte, 415 for any other body (found from the bytes), 413 over 32 MiB or for Markdown over 1 MiB, 403 without `sessions:write`.
- `artifact-cli`: `solidtrace artifact add <file>... [--caption <text>] [--session <id>]` prints one line for each file: the link, the type and the size. The Agent session is `--session`, else `CLAUDE_CODE_SESSION_ID`. A failed file prints `<file>: <message>` on stderr, and the command exits 1 at the end. An old server gives "this SolidTrace server is too old for Artifacts: ask the operator to upgrade it".
- `artifact-page`: `/<org>/artifacts/<id>` shows `[data-artifact="image"]` or `[data-artifact="video"]`, and `[data-section="artifact-facts"]` (caption, uploader, date, the Agent session link and `[data-review-record-link]`). The video has the speed buttons 0.25x, 0.5x, 1x and 2x, and the page keeps the last speed for the viewer.
- `artifact-bytes`: `/<org>/artifacts/<id>/file` streams the bytes with `Range` (206), with the stored `Content-Type`, `X-Content-Type-Options: nosniff`, `Content-Security-Policy: sandbox`, `Content-Disposition: inline`, `Cache-Control: private` and an `ETag` (304 on `If-None-Match`). A deleted file gives 410.
- `artifact-lists`: `/<org>/artifacts` has a block `[data-session="<id>"]` for each of the 100 Agent sessions with the newest uploads, the newest first: `[data-session-title]`, the newest upload `[data-newest]`, `[data-session-facts]` (person, repository, `[data-review-record-link]`, number of files), and the strip of `[data-artifact]` tiles in upload order, with `[data-mark="video"]`, `[data-mark="text"]` or `[data-mark="deleted"]`. The popup's Previous and Next stay in one session. The Agent session page and the Review record page show the same strip in `[data-section="artifacts"]`.
- `artifact-markdown`: the popup and the page of a Markdown file fetch its bytes and show them as Markdown in `[data-artifact="text"]`, at most 72ch wide. Raw HTML is not drawn.
- `artifact-access`: signed out goes to sign-in and back to the same URL. A member of another Organization gets 404 for the page and the file.
- `artifact-retention`: Settings → Agent sessions has `[data-section="artifact-retention"]` (Organization admins, 1 to 3650 days). The daily pass deletes the bytes of older files and sets their `deleted_at`. The page then has `[data-notice="artifact-deleted"]`.

## How to get to it (user POV)

- A link in a PR body that `open-pr` or `update-pr` wrote: `Screenshot: <caption>` or `Video: <caption>`.
- Sidebar group **Coding agents**, link **Artifacts**, which opens `/<org>/artifacts`.
- The Artifacts list on an Agent session's page and on a Review record's page.
- Settings → Agent sessions, Artifact Retention (Organization admins).
- The CLI: `solidtrace artifact add`, signed in with `solidtrace login`.

## Driving it with verify

Preconditions:

- The baseline stack is up, and `"$V" doctor` is all `ok`.
- Agent sessions are on for `solid-trace-org`, and you have a `sessions:write` token. In the stack, `"$V" run -- bin/rails runner <file>` with a file that calls `AgentSessionsSettings.turn_on(organization:, user:, entries: ["github.com/example/shop"], confirmed: true)` and `ApiToken.issue!(user:, name:, scopes: ["sessions:write"], organization_id:)`, and writes the secret to a file. Never print the token.
- For the CLI, build it from the checkout (`cd cli && go build -o <dir>/solidtrace ./cmd/solidtrace`) and run it with `SOLIDTRACE_CONFIG_DIR` set to a new folder, so that your own CLI sign-in does not change. Sign in to the stack with `solidtrace login --device`.

- **Upload with curl.** `curl -s -w '\n%{http_code}\n' -X POST "http://localhost:4510/api/agent/v1/agent-sessions/$(cat /proc/sys/kernel/random/uuid)/artifacts?caption=Shot" -H "Authorization: Bearer $(cat <token file>)" --data-binary @shot.png`. Pass: 201 and a JSON line whose `url` is `http://localhost:4511/solid-trace-org/artifacts/<id>`. The same command with the same session and file gives 200 and the same `id`. A binary file such as a PDF gives 415, an SVG or HTML file is kept as `text/markdown`, a 33 MiB file gives 413, and a Markdown file over 1 MiB gives 413.
- **Upload with the CLI.** `SOLIDTRACE_CONFIG_DIR=<dir> <dir>/solidtrace artifact add shot.png clip.webm --caption "Review records list" --session <uuid>`. Pass: two lines, each a link, a type and a size, and exit 0. Without `--session`, the command takes `CLAUDE_CODE_SESSION_ID`, which Claude Code sets in its Bash tool.
- **A Markdown file.** `solidtrace artifact add report.md --caption "Flow report" --session <uuid>`. Pass: one line with the link, `text/markdown` and the size. Sign in as the member, and read `/<org>/artifacts/<id>/file` with the session cookie: 200, `Content-Type: text/markdown; charset=utf-8`, `nosniff`, `Content-Security-Policy: sandbox`, and the text of the file.
- **Where the bytes go.** With no bucket (the stack), the file is `<run>/stack/artifacts/evidence/org=<org id>/<id>.<ext>`, and `<run>/stack/artifacts/tmp/` is empty after the upload. The row: `"$V" run -- bin/rails runner 'p Artifact.order(:created_at).last.attributes.slice("id", "agent_session_id", "content_type", "byte_size", "storage_key", "deleted_at")'`.
- **A range read.** `curl -s -H 'Range: bytes=100-199' http://127.0.0.1:4512/artifacts/<id>/content -o part.bin`, then `cmp part.bin <(dd if=shot.png bs=1 skip=100 count=100 status=none)`. Pass: 206, and `cmp` is silent.
- **The page, the video and the lists.** `"$V" flow --video -- e2e/flows/artifacts.spec.ts`. Pass: the signed-out member lands on the PNG's page after sign-in, and the image has `naturalWidth` > 0. The video reaches `currentTime` ≥ 5 with a 206. At 0.5x it moves 0.4 to 0.6 s of media in each second of wall time, and 0.5x stays after a reload. The headers are in `flow/headers.txt`. The Agent session page shows the files in upload order; the Artifacts page shows the session's block with its files in upload order, with the video and deleted marks. Artifacts is the one lit entry in the sidebar. A member of another Organization gets 404 for both pages and both files.
- **By Agent session, and Markdown.** `"$V" flow -- e2e/flows/artifacts-by-session.spec.ts`. Pass: two sessions, the one with the newest upload first; the Markdown popup shows the heading, the bold text and the table, and no raw HTML element; Next stops at "2 of 2" in the session; at 390 px the page has no sideways scroll, the time is under the title, and two tiles are in one row.
- **One page, signed in.** `"$V" snap --path /solid-trace-org/artifacts/<id> --name artifact-page --as member --wait-text <caption>`. Pass: status 200 and no page errors.
- **Artifact Retention.** `"$V" flow -- e2e/flows/artifact-retention.spec.ts`. Pass: the admin sets 1 day on Settings → Agent sessions (0 is refused), the flow moves a file's `created_at` 2 days back, then `POST http://127.0.0.1:4512/retention` runs the daily pass now. The page then shows `[data-notice="artifact-deleted"]` with the date, the file URL gives 410, and the bytes are gone from `<run>/stack/artifacts/evidence/`.
- **Proof.** The traces, the videos and the screenshots in `<run>/evidence/flow-<time>/`, and the rows and files above.

## Gotchas

- A new stack has Agent sessions off. Each upload then gets 403 with the reason. Turn them on first, as the precondition says.
- EventStore takes the type from the bytes, not from the name. A PNG name on HTML bytes gives `text/markdown`, and a PNG name on PDF bytes gives 415.
- Under Bun, Playwright's `page.request` fails to parse the `set-cookie` of an answer. To read the bytes route by hand, take the cookies from `page.context().cookies()` and send them with curl.
- `POST /retention` is on the query port (loopback only). It runs the whole daily pass, Log Retention too. Use it only on your own stack.
- Do not upload a file that has a secret on it. The agent decides what is safe to upload.
