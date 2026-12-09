# Listener check

Checks that a listener who sees no slide and no code can follow the narration, and that they get the points of the goal in SKILL.md that the video gives. A slide check does not find these problems, because a reader who sees the code on the slide understands a code name read aloud.

1. Write the spoken lines to a file:

   ```sh
   python3 ${CLAUDE_SKILL_DIR}/../same-page/brief.py <folder>/beats.json --say-lines > <folder>/listener/lines.txt
   ```

2. Start a fresh subagent with this prompt. Give it only the path. Replace `<topic>` with what the PR changes, in 10 words or fewer, with no code names.

   > I'm a developer on a review call. My teammate is walking me through their change about <topic>. I'm only listening: I can't see their screen and I haven't seen the code. Read `<folder>/listener/lines.txt`: it is everything they said, one numbered line at a time. Open no other file.
   >
   > Go through the lines in order. For each line, mark it OK or LOST:
   > - LOST when a phrase is not normal English to a listener (for example, it sounds like code names or keys read aloud, such as "source share"), or when the line uses a word that no earlier line explained. Quote the phrase. Do not work out from your own knowledge what code it might stand for, and do not guess what they meant.
   > - OK when you can say what you now know in plain words.
   >
   > Reply with a table: line number, OK or LOST, and for LOST the quoted phrase. Then the count of LOST lines.
   >
   > Then, in your own words and from the lines only, answer:
   > 1. What does the change do, and why?
   > 2. Where in the system does it sit?
   > 3. What did they ask you to check?
   > 4. Where do they tell you to start reading the code, and what can you skip?
   >
   > Write "not said" for an answer that the lines do not give. Under 500 words.

3. Rewrite each LOST line in `beats.json`: say what the code does in plain words, or explain the word in an earlier line. Change only the `say`, not the slide.
4. Compare the four answers with the review canvas. Each answer that is wrong, that misses an item, or that is "not said" points to a scene to fix. Fix it: in the `say` line, or in the slide too when the scene does not have the fact.
5. Run steps 1 to 4 again with a new subagent: one that heard the old lines knows too much. Stop when there are 0 LOST lines and the four answers agree with the canvas, or after 4 rounds. Then tell the person which lines are still LOST and which answers are still wrong.

The verdict on a borderline line can change from one run to the next. Rewrite a line that was LOST in any round, even when a later round marks it OK.
