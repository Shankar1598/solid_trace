# Same-page video

Make the video only when the person asks for one. Like the brief, it is for the person who asked, unless they name another viewer: do not ask who watches it. It uses the beat file of `brief.md`, after its check (step 3). Let `<folder>` be the beat file's folder, and `<script>` be `brief.py` in the folder of this file.

First add a `say` line to each beat: what the voice says while the item is on the screen. The line can add words that help the ear, such as "One." or "Reason:", but no fact that its item does not have. Do not say "this video": say "this brief". Put 5 items or fewer on one scene: put a longer list in two scenes with one name, for example "Decisions (1 of 2)" and "Decisions (2 of 2)". The page shows them as one.

Then clean the `say` lines with pstack's `unslop`. The Skill tool does not run it, so read its file and follow it. Find the file with `ls -d ~/.claude/plugins/cache/*/pstack/*/skills/unslop/SKILL.md 2>/dev/null | sort -V | tail -1`. Check each `say` line against each of its rules, and rewrite each line that breaks one. Change only the `say` lines: the other text of the beats passed the check of `brief.md`. A rewrite keeps the facts of its item and adds none. It also keeps the names that the item uses, and the words that help the ear, such as "One." and "Reason:". With no pstack, skip this step and say so in your reply.

## GSAP

The video uses GSAP 3.15.0 (`gsap.min.js`), which is free to use but not open source. The script reads where to get it from `same_page.gsap` in `.solidtrace.yml`, at the root of the repository (in a submodule, the superproject's root):

```yaml
same_page:
  gsap: gs://<bucket>/vendor/gsap/3.15.0/gsap.min.js
```

The value is a `gs://` URL (the script reads it with `gcloud storage cat`), an `https://` URL, or `npm` for the public npm registry. The script checks the file's sha256 and keeps it in `~/.cache/same-page/`.

Read `same_page.gsap` before you ask: when it has a value, use it and do not ask. When no `.solidtrace.yml` gives it, ask the person once, at this step, not in **Not sure**: "The video needs GSAP 3.15.0. Do you want to keep a copy in your own bucket, or are you OK with a download from the public npm registry?" The default is their bucket: give them these commands, and write the `gs://` URL that they give you in `.solidtrace.yml`. Write `npm` only when they say that the public registry is OK.

```sh
cd "$(mktemp -d)"
curl -fsSLO https://registry.npmjs.org/gsap/-/gsap-3.15.0.tgz
tar xzf gsap-3.15.0.tgz package/dist/gsap.min.js
shasum -a 256 package/dist/gsap.min.js   # 92bb9a96476f983d212a2bc4f54c889039c1696dd4461d40a736860938570fbb
gcloud storage cp package/dist/gsap.min.js gs://<bucket>/vendor/gsap/3.15.0/gsap.min.js
```

## Make it

Run in the background:

```sh
uv run --script <script> <folder>/beats.json --video
```

It needs `uv`, `ffmpeg` and Node 22.19 or later. SolidTrace's setup script installs them. When `uv` is not on `PATH`, use `~/.local/bin/uv`. The voice (Kokoro) runs on this machine, so the words of the ask do not go out. The first run downloads the voice model (350 MB) and HyperFrames' Chrome. A video of 2.5 minutes takes 3 to 6 minutes, most of it the render, which uses all the CPU. A rerun voices again only the lines that changed.

It writes `same-page.mp4`, `narration.md` (each line with its time) and `stills/`, one frame from the end of each scene, next to the beat file. Look at each still. When an item is cut, or two items overlap, make the text shorter or split the scene, and run it again. A line made shorter needs no new check.

Give the person the path of `same-page.mp4`, next to the page.
