# Upload the files that prove a PR

Upload to SolidTrace only the files that prove this PR. A reviewer who is a member of the Organization opens each link in Console after sign-in.

**Which kind.**

- A screenshot or a video, when the proof has a picture.
- A Markdown text file (`.md`, in UTF-8, at most 1 MiB) for proof with no picture, for example a test report, or a CLI transcript in a fenced code block.
- An HTML page (`.html`, in UTF-8, at most 8 MiB, starting with `<!doctype html>` or `<html>`) only when a reviewer must use the proof to see it, for example a table to filter. Its one file holds all of its scripts and styles, and each picture as a `data:` URL, because Console blocks each request to another host.

**Look at each file before you upload it.** Each member of the Organization can see it, and no person confirms it, so upload only a file that shows no secret, token, password or private data. Read each Markdown file and the source of each HTML page in full. For a video, read the steps of its flow, and look at frames of it or at screenshots of the same pages.

Upload each file in its own call, with a caption that says what the file proves, in at most 200 characters:

```bash
solidtrace artifact add ~/.cache/solid-trace/verify/runs/20261122T085753Z-s1/evidence/review-records-list.png --caption "The Review records list, newest PR first"
```

The command prints the link, the type and the size, for example `https://console.example.com/acme/artifacts/7c1d2e3f-4a5b-4c6d-8e9f-0a1b2c3d4e5f image/png 84 KB`. Give each link a short label that says what the file shows, for example `Logs page [before](<link>) / [after](<link>) · [Video: the chart menu](<link>)`. Start the label of a video with `Video:`, of an HTML page with `Page:`, and of a Markdown file with `Text:`.

When a call fails, write no link for its file, and give the file and the printed error in the final reply. For example, an old SolidTrace server says `this SolidTrace server is too old for Artifacts: ask the operator to upgrade it`.

To replace a wrong file and keep its link, run `solidtrace artifact update LINK FILE`.
