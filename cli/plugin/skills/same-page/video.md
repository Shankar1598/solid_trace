# Same-page video

The video is for a person who was not in this conversation, for example a senior dev who checks that a dev and their agent are on track. After it, the viewer must know what will be built, why, each decision and its reason, and what is not sure. Then they confirm or correct each item.

## 1. Write the beat file

Write `~/.cache/same-page/<slug>/beats.json`, with `<slug>` a short name of the ask. Do not write it in the repository.

```json
{"title": "Dev environments: are we on the same page?",
 "scenes": [
  {"kicker": "Decisions, and why", "beats": [
   {"say": "One. A dev environment is a new kind of Run.", "show": {"decision": [1, "A dev environment is a new kind of Run"]}},
   {"say": "Reason: the Run path already starts a new VM and gives a person a shell. We do not build these again.", "show": {"because": [1, "The Run path already starts a VM and gives a shell."]}}]}]}
```

Each beat is one line of the voice (`say`) and the one item (`show`) that comes on the screen when the line starts. The items of a scene stay until the scene ends. The kinds of `show`:

| Kind | Value | Use |
|---|---|---|
| `h1`, `h2` | text | the title, a scene heading |
| `term` | [word, meaning] | a word the viewer needs |
| `flow` | [step, step, ...] | how a thing moves through the system |
| `card` | [label, text] | Problem, Goal, Why |
| `code` | [line, ...] | a command (start it with `$ `) and what it prints |
| `decision` | [number, text] | a decision |
| `because` | [number, text] | its reason, after the decision |
| `step` | text | one step of the Done check |
| `out` | text | one item that is out of scope |
| `question` | [question, guess] | one item that is not sure |

Use these scenes, in this order. The `kicker` is the scene's name in the chapter bar: 3 words or fewer.

1. **Where we start**: the parts of the system that the ask touches, and each word that a later scene uses. Use `term` and `flow`. Write for a viewer who knows the product, but not this part of it.
2. **What I understood**: Problem, Goal and Why, as three `card`s.
3. **How it is used**: the real command and what it prints, or the screen that the person uses. Use the exact names from the spec. Leave the scene out when there is nothing to show.
4. **Decisions, and why**: each decision, then its `because`. Leave the scene out when no decisions were taken.
5. **Done means**: the Done check, as `step`s.
6. **Out of scope**: `out` items.
7. **Not sure**: one `question` with your guess for each item.
8. **Your turn**: `h1` "Aligned? Confirm, or correct any item."

Rules for the words. Follow `wait-what`, as in step 2 of SKILL.md.

- Explain each word the first time that the voice says it.
- Each `because` tells what the decision gives the users or the system, in plain words. "X can come later" is not a reason: say what waiting gives.
- When two decisions seem to disagree, say how both are true.
- The screen text is a short form of the voice. The viewer must not read one thing and hear another.
- One idea in each line, and 30 words or fewer.
- 5 items or fewer on one scene. Put a longer list in two scenes, for example "Decisions (1 of 2)".

## 2. Make the video

Run in the background:

```sh
uv run --script <folder of this file>/make-video.py ~/.cache/same-page/<slug>/beats.json
```

It needs `uv`, `ffmpeg` and Node 22 or later. The voice (Kokoro) runs on this machine, so the words of the ask do not go out. The first run downloads the voice model (350 MB) and HyperFrames' Chrome. A video of 2.5 minutes takes about 3 to 4 minutes, most of it the render. A rerun voices again only the lines that changed.

It writes `same-page.mp4`, `narration.md` (each line with its time) and `stills/`, one frame from the end of each scene, next to the beat file. Look at each still. When an item is cut, or two items overlap, make the text shorter or split the scene, and run it again.

## 3. Check it with a fresh viewer

Do this before a reviewer sees the video.

1. Write `probes.md` next to the beat file: 6 statements from a plan that a dev could write after the video. Make 4 of them disagree with the video, each on a different decision or out-of-scope item, and 2 agree with it. Do not write which is which in the file.
2. Start a subagent with no context of this conversation. Give it this task: "Read `<folder>/narration.md`, and look at the images in `<folder>/stills/` in order. They are the voice and the screens of a video about work that will start. In your own words, write what will be built, why, each decision with its reason, what done means, what is out of scope, and what is not sure. Then read `<folder>/probes.md`. For each statement, answer MATCHES, DRIFTS or CAN'T TELL from the video, with one sentence why. Last, list what in the video was not clear."
3. Each wrong answer, CAN'T TELL and unclear item points to a beat to fix. Fix the beat file, make the video again, and check it again with a new subagent. Stop when the viewer answers all 6 correctly.

## 4. Give it

Give the person the path of `same-page.mp4`, and the results of the check. The reviewer watches it and confirms or corrects each item. Put each correction in the beat file, and make the video again.
