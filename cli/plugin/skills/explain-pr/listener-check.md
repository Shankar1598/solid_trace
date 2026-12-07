# Listener check

Checks that a listener who sees no slide and no code can follow the narration. A slide check does not find these problems, because a reader who sees the code on the slide understands a code name read aloud.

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
   > Reply with a table: line number, OK or LOST, and for LOST the quoted phrase. Then the count of LOST lines. Under 400 words.

3. Rewrite each LOST line in `beats.json`: say what the code does in plain words, or explain the word in an earlier line. Change only the `say`, not the slide.
4. Run steps 1 to 3 again with a new subagent. Stop at 0 LOST lines, or after 4 rounds. Then tell the person which lines are still LOST.

The verdict on a borderline line can change from one run to the next. Rewrite a line that was LOST in any round, even when a later round marks it OK.
