# Upload the files that prove a PR

Upload to SolidTrace the screenshots, videos, HTML pages and Markdown text files that prove this PR, for example the files of a verify-solidtrace run. They are in the run directory that its `up` command printed as its last line: each screenshot at `<run>/evidence/<name>.png`, and each video of a `flow --video` at `<run>/evidence/flow-<HHMMSS>/playwright/<test>/*.webm`. Upload only the files that prove this PR. A reviewer who is a member of the Organization opens each link in Console after sign-in.

**Which kind.** A screenshot or a video, when the proof has a picture. A Markdown text file (`.md`, in UTF-8, at most 1 MiB) for proof that has no picture, for example a test report, or a CLI transcript in a fenced code block: Console shows it as it shows the PR body. An HTML page (`.html`) only when a reviewer must use the proof to see it, for example a test report with a table to filter, or a chart to click.

**An HTML page** must hold all of its scripts, styles and pictures in its one file: `<script>` and `<style>` in the page, and each picture as a `data:` URL. Console shows it in a locked frame, where its script runs, and blocks each CDN library, web font and request to another host, so a page that needs one does not work. The page starts with `<!doctype html>` or `<html>`, is in UTF-8, and is at most 8 MiB.

**Look at each file before you upload it.** Each member of the Organization can see it, so upload only a file that shows no secret, token, password or private data. You decide which files are safe, and no person confirms each file. Read each Markdown file and the source of each HTML page in full. To check a video (`.webm`), read the steps of its flow, and look at the screenshots of the same pages, or at frames of the video when a tool on the machine can extract them.

Upload each file in its own call, with a caption that says what the file proves, in at most 200 characters:

```bash
solidtrace artifact add ~/.cache/solid-trace/verify/runs/20261122T085753Z-s1/evidence/review-records-list.png --caption "The Review records list, newest PR first"
```

For each file, the command prints one line: the link, the type and the size, for example `https://console.example.com/acme/artifacts/7c1d2e3f-4a5b-4c6d-8e9f-0a1b2c3d4e5f image/png 84 KB`. Give each link a short label that says what the file shows, for example `Logs page [before](<link>) / [after](<link>) · [Video: the chart menu](<link>)`. Start the label of a `video/` file with `Video:`, of an HTML page (`text/html`) with `Page:`, and of a Markdown file (`text/markdown`) with `Text:`. In a PR body, the video of the whole journey goes in the first line of Verification.

When a call exits with a code that is not 0, write no link for its file, and continue. In the final reply, give the file and the error that the command printed. For example, an old SolidTrace server says `this SolidTrace server is too old for Artifacts: ask the operator to upgrade it`.

When you uploaded a wrong file, run `solidtrace artifact update LINK FILE`. It replaces the file and keeps the link, so the links in the body stay correct.
