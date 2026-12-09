# Same-page brief

The brief is for the person who asked, unless they name another reader, for example their team or a reviewer. Do not ask who reads it, and do not put that question in **Not sure**. Write it so that the person can share it later: a reader who was not in this conversation must understand it too. After it, the reader must know what will be built, why, each decision and its reason, and what is not sure. Then they confirm or correct each item.

## 1. Write the beat file

Write `~/.cache/same-page/<slug>/beats.json`, with `<slug>` a short name of the ask. Do not write it in the repository.

```json
{"title": "Dev environments: are we on the same page?",
 "scenes": [
  {"kicker": "Decisions, and why", "beats": [
   {"show": {"decision": [1, "A dev environment is a new kind of Run"]}},
   {"show": {"because": [1, "The Run path already starts a new VM and gives a person a shell, so we do not build these again."]}}]}]}
```

Each beat is one item (`show`) of the page, in the order of the page. The kinds of `show`:

| Kind | Value | Use |
|---|---|---|
| `h1`, `h2` | text | the title, a scene heading |
| `term` | [word, meaning] | a word the reader needs |
| `flow` | [step, step, ...] | how a thing moves through the system |
| `card` | [label, text] | Problem, Goal, Why |
| `code` | [line, ...] | a command (start it with `$ `) and what it prints |
| `decision` | [number, text] | a decision |
| `because` | [number, text] | its reason, after the decision |
| `step` | text | one step of the Done check |
| `out` | text | one item that is out of scope |
| `question` | [question, guess] | one item that is not sure |
| `diagram` | {"nodes": [[id, label, note], ...], "edges": [[from, to, label], ...]} | how 3 to 12 parts connect (see below) |

Use these scenes, in this order. The `kicker` is the scene's name in the page's menu: 3 words or fewer.

1. **Where we start**: the parts of the system that the ask touches, and each word that a later scene uses. Use `term` and `flow`. Write for a reader who knows the product, but not this part of it.
2. **What I understood**: Problem, Goal and Why, as three `card`s.
3. **Using it**: the real command and what it prints, or the screen that the person uses. Use the exact names from the spec. Leave the scene out when there is nothing to show.
4. **Decisions, and why**: each decision, then its `because`. Leave the scene out when no decisions were taken.
5. **Done means**: the Done check, as `step`s.
6. **Out of scope**: `out` items.
7. **Not sure**: one `question` with your guess for each item.
8. **Your turn**: `h1` "Aligned? Confirm, or correct any item."

Add a `diagram` only when words cannot show the shape, so that a reader must put it together from many decisions: two or more paths join or split across 3 or more parts, or a thing goes back to an earlier part and goes again (a retry, a state that comes back). An answer that goes back to the part that asked is not such a loop. A `flow` is enough for a line of steps. Most briefs have no diagram, and a big one has one or two. Put it in **Where we start** for the parts that exist, or in **Using it** for the new path. List the nodes in the order that things move, so that an edge to an earlier node draws as a loop back. Each note tells what the part does in this work, in one sentence. The page draws the parts from top to bottom, lists the notes under it, and highlights a part, its arrows and its note when the reader clicks it.

Rules for the words. Follow `wait-what`, as in step 2 of SKILL.md.

- Explain each word the first time that an item uses it.
- Each `because` tells what the decision gives the users or the system, in plain words. "X can come later" is not a reason: say what waiting gives.
- When two decisions seem to disagree, say how both are true.
- One idea in each item, and 30 words or fewer.
- Do not count the items in a heading ("Five decisions"): the count goes wrong when an item is added.
- Do not write "this page": write "this brief". The video uses the same items.

## 2. Make the page

Let `<folder>` be the beat file's folder, and `<script>` be `brief.py` in the folder of this file. Run `python3 <script> <folder>/beats.json`. It writes `<folder>/same-page.html` in less than a second. The page has no outside files, so the person can send it as one file.

## 3. Check it with a fresh reader

1. Write `<folder>/probes.md`: 6 statements from a plan that a dev could write after the brief. Make 4 of them disagree with the brief, each on a different decision or out-of-scope item, and 2 agree with it. Do not write which is which in the file.
2. Start a subagent with no context of this conversation, and give it this task:

   > Read `<folder>/same-page.html`. It is a brief about work that will start. You know the product and its usual tools, but nothing else about this work: do not read other files, and do not search the disk or the web.
   > 1. In your own words, write what will be built, why, each decision with its reason, what done means, what is out of scope, and what is not sure.
   > 2. List what the brief leaves open, in two groups. Group A: gaps in what will be built, or in what a person sees and does: a word or name that is not explained, a reason that does not tell why, two items that disagree, work that nobody seems to do. Group B: details of how it is built, which the build can decide later. Do not list an item that the brief marks as not sure.
   > 3. Then read `<folder>/probes.md`. For each statement, answer MATCHES, DRIFTS or CAN'T TELL from the brief, with one sentence why.

3. Compare its step 1 with what you meant, and its answers with the ones you know. Each difference, wrong answer and CAN'T TELL points to a beat to fix. Fix it, make the page again, and check again with a new subagent: one that read the old page knows too much. After 3 checks with a wrong answer or a difference, stop and tell the person what is still not clear: the ask can be not clear, not only the brief.
4. When the 6 answers are correct and step 1 says what you meant, fix each item of group A: explain it, or, when you do not know the answer, add it to **Not sure** with your guess. Leave group B out of the brief. A careful reader always finds new items, so do not check again for group A only. Make the page again.

## 4. Give it

Give the person the path of `same-page.html`, and the result of the last check: its answers, and the items of group A that you added. The person reads it, and confirms or corrects each item. Put each correction in the beat file, and make the page again.

When the person asks for a video, follow `video.md` in the folder of this file. When the person did not ask, ask once: "Do you want a narrated video of this brief too? It takes 3 to 6 minutes to make."
