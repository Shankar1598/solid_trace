---
name: admin
description: Change a SolidTrace setting for an admin, through the CLI. Use it when the person asks you to change something in SolidTrace's Settings, such as the captured repositories, the Artifact Retention, the task lists, the PR state tokens, the name or the slug of the Organization, Require two-factor, the Monitor status Integration, the email (SMTP) settings, or the instance settings. Also use it when the person asks for the JSON of the Claude Code settings for SolidTrace (telemetry or managed settings).
---

# Admin: change a SolidTrace setting

An admin asks you to change a setting that Console's Settings pages do not show, or that is faster to say than to click. The CLI changes it, with the same checks and the same effects as the page. Console decides who can change what: do not try to work around a refusal.

## 1. List the settings first

Run `solidtrace settings list` in Bash. Add `--scope organization`, `--scope agent_sessions` or `--scope instance` to see fewer rows. If it says that you are not signed in, tell the person to run `solidtrace login`, and stop. If it says that the sign-in cannot change settings, tell the person to run `solidtrace login` again.

Find the key of the setting that the person means. Run `solidtrace settings get KEY` to read its description, its type and its range. A row with `can_change: no` is one that the person's role cannot change, or a fact: tell the person that, and stop.

The `instance` rows show only to an instance admin. An email that is not set up needs `settings set instance.mail_from` before `settings set instance.smtp_address`.

## 2. Explain the change

Before you change anything, tell the person in plain words:

- the key, the value now and the value that you will set;
- what the description says that the change does (who it affects, and what stops or starts).

Wait for their answer when the change is large or hard to undo: a new captured repository, a new slug (it breaks the existing links), `instance.console_url` (it signs out the clients), a lower `instance.local_cache_hours` (read its description), or a removed token. For a small change that the person asked for in clear words, go on.

## 3. Get the yes for a confirm

A setting with `needs_confirm: yes` (`agent_sessions.captured_repositories`) uploads the Agent sessions of engineers, and each member of the Organization can read them. Do not use `--confirm` until the person says yes to the capture notice.

1. Run the command with no `--confirm`. Console refuses it and prints the capture notice.
2. Show the notice to the person, word for word, and the repositories that you add (`settings get` shows the repositories now).
3. Ask: "Did you tell the engineers whose Agent sessions upload, and that each member can read them?"
4. Only when the person answers yes, run the command again with `--confirm`.

The same flag accepts the loss of Passkeys when `instance.console_url` moves to another host: Console prints the counts. Tell the person the counts, and use `--confirm` only after their yes. Never use `--confirm` to make a refusal go away.

## 4. Change it

- A value: `solidtrace settings set KEY VALUE`.
- A list: give each entry as a VALUE, such as `solidtrace settings set agent_sessions.captured_repositories github.com/acme/shop 'github.com/acme/*'`. The list that you give is the whole list: start from the entries that `settings get` shows. One empty VALUE (`""`) empties it.
- Remove or clear: `solidtrace settings set KEY --unset`.
- Never put a secret in a command. For a `secret` type (`agent_sessions.github_token`, `agent_sessions.bitbucket_token`, `instance.smtp_password`), ask the person to type it themselves in their own terminal, outside Claude Code: `solidtrace settings set KEY`. The command asks for the secret at a hidden prompt. (A `!` command in Claude Code has no terminal, so it cannot ask.) A script can send the secret on stdin with `--stdin`. You do not read it, you do not repeat it, and you do not write it in a file or in a message. When the person says that it is done, check it with `solidtrace settings get KEY`: it must show `<set>`.
- Never print a token. A secret shows only as `<set>`, `<unset>` or `<unreadable>`. `<unreadable>` means that the secret of Console changed: the person gives the token again.

If Console refuses the change, read its message, tell the person, and fix the value. Do not retry the same command.

## 5. Check

Run `solidtrace settings get KEY` again, and tell the person the new value (or `<set>` for a secret) and the effects that the answer lists in `notes`.

Other commands:

- `solidtrace settings history` lists who confirmed the capture notice, when, and for which repositories.
- `solidtrace settings test-email [--to ADDRESS]` sends a test email with the saved settings (an instance admin only). Run it after a change of the email settings.
- `solidtrace admin snippets telemetry` and `solidtrace admin snippets managed-settings [--with-telemetry]` print the JSON of the Claude Code settings for SolidTrace. Show it to the person, or write it to the file that they name.
