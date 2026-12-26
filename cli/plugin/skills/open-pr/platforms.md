# Where the PR lives

`open-pr` and `update-pr` do the same few actions on the PR. This file gives the call for each action on each platform. Find the platform from `git remote get-url origin`: github.com or bitbucket.org. A Run is a factory Run (`$SOLIDTRACE_AGENT_SOCKET` is set). Local mode is the `local` argument.

Never put a comment, a reply, a body or a token on a command line, because the shell runs what a comment holds, such as `$(…)`, and other users can read command lines. Write each one to a file in `$dir`, and give the file. The one exception is the Run calls below: `"$(cat "$dir/body.md")"` in double quotes gives the file's text, which the shell does not run.

On bitbucket.org, send each request to `https://api.bitbucket.org/2.0/repositories/<workspace>/<repo>` (the base below) with curl. Give the token's header on standard input, with a shell builtin, and never in a file. When `BITBUCKET_EMAIL` is set, `BITBUCKET_TOKEN` is a person's Atlassian API token, which Bitbucket takes only with Basic auth and the account's email: `printf 'Authorization: Basic %s\n' "$(printf '%s:%s' "$BITBUCKET_EMAIL" "$BITBUCKET_TOKEN" | base64 | tr -d '\n')" | curl -H @- …`. Otherwise it is an access token of a repository, a project or a workspace, as a Run gets: `printf 'Authorization: Bearer %s\n' "$BITBUCKET_TOKEN" | curl -H @- …`. Build each JSON body with a tool that escapes text, write it to a file, and give it as `--data @<file>`. Do not use `-v` or `--trace`, and do not print the token. When `BITBUCKET_TOKEN` is not set, tell the person to run `solidtrace bitbucket login` in a terminal (a `!` command has no terminal), and then to start a new Claude Code session. Never ask for the token in the conversation or in a file.

## The local PR file

The PR file is `$(git rev-parse --git-common-dir)/solidtrace-pr/<branch>.md`, with each `/` of the branch name changed to `-`. It holds a `# <title>` line, the base, the head (`git rev-parse HEAD`), then the body. Git does not track this folder.

## Find the open PR of the branch

- **github.com**: `gh pr view <branch> --json number,url,body,baseRefName` (it fails when there is none).
- **bitbucket.org**: `GET <base>/pullrequests?q=source.branch.name="<branch>" AND state="OPEN"`.
- **Local mode**: the PR file, when it exists.

## Open a PR

- **Run**: `solidtrace pr --title "<title>" --description "$(cat "$dir/body.md")" --record "$dir"`.
- **github.com**: `gh pr create --base <base> --title "<title>" --body-file "$dir/body.md"`.
- **bitbucket.org**: `POST <base>/pullrequests` with `{"title": ..., "description": <body>, "source": {"branch": {"name": <branch>}}, "destination": {"branch": {"name": <base>}}}`. The PR's URL is `links.html.href` in the answer. With no token, give the person `https://bitbucket.org/<workspace>/<repo>/pull-requests/new?source=<branch>&dest=<base>` and the path of `body.md`.
- **Local mode**: write the PR file. A later local run writes over it.

## Change the PR body

- **Run**: `solidtrace pr --title "<title>" --description "$(cat "$dir/body.md")" --record "$dir"`, which changes the Run's PR in place.
- **github.com**: `gh pr edit <number> --body-file "$dir/body.md"`.
- **bitbucket.org**: `PUT <base>/pullrequests/<id>` with `{"description": <body>}`.
- **Local mode**: write the PR file again.

## When the PR gate refuses

In a Run, a refusal has `the PR gate of the Project <slug> refused this call`, and one `- <item>:` line with its repair for each missing item.

- Do each repair. After a new commit, block or decision, delete `$dir/body.md`, make the record again and push (steps 4 and 5 of `open-pr`), and write the body again (step 6). Then run the same call.
- When the same item is refused a second time, run `solidtrace review record finish "$dir" --pr none`, because the report ends the Run's Execution. Then run `solidtrace report --outcome needs-a-person --summary "<what you did>" --question "<the item, and what it needs>"`.
- `flag provided but not defined: -record` is an older CLI: run the call without `--record`.
