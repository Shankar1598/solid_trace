#!/bin/sh
# Installs or upgrades SolidTrace for Claude Code on this machine: the
# solidtrace CLI of a release, the SolidTrace marketplace and the solidtrace
# plugin (capture and the review skills), the pstack plugin when it is
# not there, and the tools of same-page's videos (uv, ffmpeg and Node) when
# they are not there. In a terminal, when no Bitbucket token is set, it asks one
# question: whether you open pull requests on bitbucket.org. On yes it runs
# solidtrace bitbucket login. Else it asks no questions. Run it again to
# upgrade.
#
#   curl -fsSL https://raw.githubusercontent.com/Shankar1598/solid_trace/main/cli/setup-claude-code.sh | sh
#
# Environment:
#   SOLIDTRACE_VERSION      the release, such as v0.24.3 (default: the newest)
#   SOLIDTRACE_INSTALL_DIR  the folder of solidtrace (default: ~/.local/bin)
#   SOLIDTRACE_CONSOLE_URL and SOLIDTRACE_INGEST_URL   sign in when this
#                           machine has no sign-in (Console's Capture setup
#                           page gives both)
#   SOLIDTRACE_AUTO_UPDATE=1  turn on auto-update: after each upload, the
#                           background capture installs the release of your
#                           SolidTrace instance when it is newer (see
#                           solidtrace auto-update)

set -eu

# All of the script is in main, so that through curl | sh, sh reads all of it
# before a command can read stdin.
main() {
  REPOSITORY="Shankar1598/solid_trace"
  MARKETPLACE="solidtrace"
  BIN_DIR="${SOLIDTRACE_INSTALL_DIR:-$HOME/.local/bin}"
  ST="$BIN_DIR/solidtrace"
  CLAUDE_SETTINGS="${CLAUDE_CONFIG_DIR:-$HOME/.claude}/settings.json"
  PSTACK="pstack@cursor-plugins"
  UV_VERSION="0.12.10"
  SUMMARY=""

  command -v curl >/dev/null 2>&1 || fail "curl is necessary, and it is not on PATH"
  if ! command -v claude >/dev/null 2>&1; then
    found="$(find_claude)" \
      || fail "claude is necessary. It is not on PATH, in ~/.local/bin or ~/.claude/local, or in the extensions of VS Code, Cursor or Windsurf"
    info "Using $found: claude is not on PATH"
    PATH="${found%/*}:$PATH"
    export PATH
  fi

  VERSION="${SOLIDTRACE_VERSION:-}"
  if [ -z "$VERSION" ]; then
    latest="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$REPOSITORY/releases/latest")" \
      || fail "could not find the newest release of $REPOSITORY"
    VERSION="${latest##*/}"
  fi
  case "$VERSION" in
    v[0-9]*) ;;
    *) fail "a release is a tag such as v0.24.3, not $VERSION" ;;
  esac
  # A release before the marketplace file was in the repository has no
  # plugin that this script can add. Stop before the script changes a thing.
  curl -fsSIL -o /dev/null "https://raw.githubusercontent.com/$REPOSITORY/$VERSION/.claude-plugin/marketplace.json" \
    || fail "$VERSION has no .claude-plugin/marketplace.json, so this script cannot add its plugin: use a newer release"
  RELEASE_URL="https://github.com/$REPOSITORY/releases/download/$VERSION"
  # The release workflow publishes the CLI some minutes after the tag. Stop
  # before the plugin moves, so that the plugin and the CLI stay at one
  # release.
  curl -fsSIL -o /dev/null "$RELEASE_URL/install.sh" \
    || fail "$VERSION has no published install.sh yet. Try again when its release is published"
  info "SolidTrace $VERSION (now: $("$ST" version 2>/dev/null || echo "no solidtrace in $BIN_DIR"))"

  # The marketplace is the file .claude-plugin/marketplace.json of the
  # repository at the release's tag. Claude Code clones only that folder and
  # the plugin's. It does not add a marketplace of the same name at another
  # tag, so a move to a new tag removes the marketplace first. That also
  # removes its plugins (also solidtrace-skills, of v0.24.3 and earlier), and
  # the plugin keeps no data. When the add at the new tag fails, the script
  # adds the old marketplace and the plugin again: with no plugin, no hook
  # starts solidtrace, so auto-update cannot repair the machine.
  old=""
  if marketplace_at_tag; then
    info "The SolidTrace marketplace is at $VERSION already"
  else
    old="$(claude plugin marketplace list --json </dev/null 2>/dev/null | marketplace_object "$MARKETPLACE" || true)"
    if [ -n "$old" ]; then
      info "Removing the SolidTrace marketplace and its plugins, to add it at $VERSION"
      claude plugin marketplace remove "$MARKETPLACE" </dev/null || fail "could not remove the $MARKETPLACE marketplace"
    fi
    info "Adding the SolidTrace marketplace at $VERSION"
    add_marketplace "$REPOSITORY#$VERSION" \
      || restore_marketplace "$old" "could not add the $MARKETPLACE marketplace at $VERSION"
  fi

  info "Installing the solidtrace plugin"
  if ! install_plugin "solidtrace@$MARKETPLACE"; then
    [ -n "$old" ] || fail "could not install solidtrace@$MARKETPLACE"
    claude plugin marketplace remove "$MARKETPLACE" </dev/null || true
    restore_marketplace "$old" "could not install solidtrace@$MARKETPLACE at $VERSION"
  fi

  # The CLI comes after the marketplace and the plugin. When they fail, the
  # script stops with the old CLI, so auto-update sees an older solidtrace
  # and tries the whole update again at its next try.
  info "Installing the solidtrace CLI in $BIN_DIR"
  curl -fsSL "$RELEASE_URL/install.sh" | SOLIDTRACE_VERSION="$VERSION" SOLIDTRACE_INSTALL_DIR="$BIN_DIR" sh \
    || fail "the CLI install failed"

  # The review skills use pstack, and autobuild needs it. When its install
  # fails, the script goes on: capture matters more.
  if plugin_installed "$PSTACK"; then
    summary "pstack: installed already"
  elif install_pstack; then
    summary "pstack: installed"
  else
    summary "pstack: the install failed. To try again, run: claude plugin marketplace add cursor/plugins; claude plugin install $PSTACK --scope user"
  fi
  video_tools
  if [ "${SOLIDTRACE_AUTO_UPDATE:-}" = 1 ]; then
    info "Turning on auto-update"
    "$ST" auto-update on 2>/dev/null \
      || summary "solidtrace $VERSION has no auto-update. Use a newer release, then run: $ST auto-update on"
  fi
  # The token goes from the terminal to settings.json through the CLI, not
  # through an agent or a file. Through curl | sh, stdin is the script, so
  # the question reads /dev/tty. A process with no terminal cannot open it.
  if [ -z "${BITBUCKET_TOKEN:-}" ] && ! grep -qs '"BITBUCKET_TOKEN"' "$CLAUDE_SETTINGS"; then
    if (: </dev/tty) 2>/dev/null; then
      printf 'Do you open pull requests on bitbucket.org? [y/N] ' >/dev/tty
      read -r answer </dev/tty || answer=""
      case "$answer" in
        [yY]*) "$ST" bitbucket login \
          || summary "Bitbucket: the token is not saved. To try again, run in a terminal: $ST bitbucket login" ;;
      esac
    else
      summary "On bitbucket.org, open-pr and update-pr need a Bitbucket API token. Run in a terminal: $ST bitbucket login. GitHub needs no token."
    fi
  fi

  # capture status exits 1 when one of its checks fails, also when this machine
  # is signed in. So read its text, not its exit code, and do not pipe it.
  status="$("$ST" capture status 2>&1 || true)"
  if printf '%s\n' "$status" | grep -q "✓ Sign-in"; then
    info "This machine is signed in already"
  elif [ -n "${SOLIDTRACE_CONSOLE_URL:-}" ] && [ -n "${SOLIDTRACE_INGEST_URL:-}" ]; then
    info "Signing in to $SOLIDTRACE_CONSOLE_URL"
    if [ "$(uname -s)" != Darwin ] && [ -z "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]; then
      "$ST" login --device --ingest-url "$SOLIDTRACE_INGEST_URL" "$SOLIDTRACE_CONSOLE_URL" || fail "the sign-in failed"
    else
      "$ST" login --ingest-url "$SOLIDTRACE_INGEST_URL" "$SOLIDTRACE_CONSOLE_URL" || fail "the sign-in failed"
    fi
  else
    summary "Sign in with the command on Console's Settings → Agent sessions → Capture setup page: $ST login --ingest-url <Ingest URL> <Console URL>"
  fi

  printf '\n'
  claude plugin list 2>/dev/null | grep -A3 -E "solidtrace@solidtrace\$" | sed 's/^/  /' || true
  printf '\n'
  "$ST" capture status 2>&1 | sed -n '1,8p' | sed 's/^/  /' || true
  printf '\nDone: SolidTrace %s. Run /reload-plugins in Claude Code, or start a new session: a running session does not load new plugins until then.\n' "$VERSION"
  printf '%s' "$SUMMARY"
}

info() { printf '==> %s\n' "$1"; }
fail() { printf 'setup: %s\n' "$1" >&2; exit 1; }
summary() { SUMMARY="$SUMMARY  - $1
"; }

# find_claude prints the path of a claude that is not on PATH: the first of
# ~/.local/bin/claude and ~/.claude/local/claude, else the newest claude of
# the Claude Code extension of an editor, by the version in the name of its
# folder, such as anthropic.claude-code-2.1.3-linux-x64. The extension
# does not put its claude on PATH.
find_claude() {
  for c in "$HOME/.local/bin/claude" "$HOME/.claude/local/claude"; do
    if [ -f "$c" ] && [ -x "$c" ]; then
      printf '%s\n' "$c"
      return 0
    fi
  done
  for editor in .vscode .vscode-insiders .vscode-server .cursor .cursor-server .windsurf .windsurf-server; do
    for c in "$HOME/$editor"/extensions/anthropic.claude-code-*/resources/native-binary/claude; do
      [ -f "$c" ] && [ -x "$c" ] || continue
      v="${c#"$HOME/$editor/extensions/anthropic.claude-code-"}"
      printf '%s %s\n' "${v%%[-/]*}" "$c"
    done
  done | sort -t. -k1,1n -k2,2n -k3,3n | tail -n 1 | cut -d' ' -f2- | grep .
}

# marketplace_object NAME reads `claude plugin marketplace list --json` and
# prints the marketplace NAME on one line, with no spaces: such as
# {"name":"solidtrace","source":"github","repo":"o/n","ref":"v0.25.0",...
marketplace_object() {
  tr -d ' \n' | tr '}' '\n' | grep -E "\"name\":\"$1\"(,|\$)"
}

# field NAME reads a line of marketplace_object and prints the text value of
# NAME, such as the repo or the ref.
field() {
  sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p"
}

# add_marketplace SOURCE adds the marketplace MARKETPLACE from SOURCE, such
# as owner/name#v0.25.0. A clone from GitHub can fail for a short time, so it
# tries 3 times.
add_marketplace() {
  tries=1
  until claude plugin marketplace add "$1" --sparse .claude-plugin cli/plugin </dev/null; do
    [ "$tries" -lt 3 ] || return 1
    info "Could not add the marketplace from $1 (try $tries of 3). Trying again in 5 seconds"
    tries=$((tries + 1))
    sleep 5
  done
}

# restore_marketplace OLD WHY runs after the move to VERSION failed for the
# reason WHY. It adds the marketplace OLD (a line of marketplace_object, or
# empty when there was none) again, installs the plugin from it, and stops
# the script.
restore_marketplace() {
  repo="$(printf '%s\n' "$1" | field repo)"
  [ -n "$repo" ] || fail "$2. Run this script again."
  ref="$(printf '%s\n' "$1" | field ref)"
  from="$repo${ref:+#$ref}"
  info "Adding the SolidTrace marketplace again from $from"
  if add_marketplace "$from" && claude plugin install "solidtrace@$MARKETPLACE" </dev/null; then
    fail "$2. The marketplace and the solidtrace plugin are again from $from. Run this script again later."
  fi
  fail "$2, and could not add the marketplace again from $from. The solidtrace plugin is not installed. Run this script again."
}

# marketplace_at_tag is true when the marketplace MARKETPLACE is REPOSITORY
# on GitHub at the tag VERSION.
marketplace_at_tag() {
  claude plugin marketplace list --json </dev/null 2>/dev/null | marketplace_object "$MARKETPLACE" \
    | grep -F "\"repo\":\"$REPOSITORY\"" | grep -qF "\"ref\":\"$VERSION\""
}

# plugin_installed NAME is true when Claude Code has the plugin NAME.
plugin_installed() {
  claude plugin list 2>/dev/null | grep -qE "(^|[[:space:]])$1\$"
}

# install_pstack adds the cursor-plugins marketplace (cursor/plugins on
# GitHub) when it is not there, and installs pstack from it for this user.
install_pstack() {
  info "Installing the pstack plugin"
  if ! claude plugin marketplace list --json </dev/null 2>/dev/null | marketplace_object cursor-plugins | grep -q .; then
    claude plugin marketplace add cursor/plugins </dev/null || return 1
  fi
  claude plugin install "$PSTACK" --scope user </dev/null
}

# video_tools installs the tools that same-page needs for its videos: uv
# in ~/.local/bin, and ffmpeg and Node with Homebrew when it is there. Each
# tool that it cannot install goes to the summary: the rest of SolidTrace
# does not need them.
video_tools() {
  missing=""
  if ! command -v uv >/dev/null 2>&1 && [ ! -x "$HOME/.local/bin/uv" ]; then
    info "Installing uv in ~/.local/bin, for the videos of same-page"
    curl -fsSL "https://astral.sh/uv/$UV_VERSION/install.sh" | UV_NO_MODIFY_PATH=1 sh >/dev/null 2>&1 || true
    [ -x "$HOME/.local/bin/uv" ] || missing="$missing uv"
  fi
  for tool in ffmpeg node; do
    if command -v "$tool" >/dev/null 2>&1; then
      continue
    fi
    if command -v brew >/dev/null 2>&1; then
      info "Installing $tool with Homebrew, for the videos of same-page"
      brew install "$tool" </dev/null >/dev/null 2>&1 || missing="$missing $tool"
    else
      missing="$missing $tool"
    fi
  done
  if command -v node >/dev/null 2>&1 \
    && ! node -e 'const [a, b] = process.versions.node.split(".").map(Number); process.exit(a > 22 || (a === 22 && b >= 19) ? 0 : 1)' 2>/dev/null; then
    missing="$missing node-22.19-or-later"
  fi
  if [ -n "$missing" ]; then
    summary "The videos of same-page need:$missing. Install them with your package manager. The other skills do not need them."
  else
    summary "Tools for the videos of same-page (uv, ffmpeg, Node): installed"
  fi
}

# install_plugin NAME installs the plugin NAME, or updates it to the
# marketplace's version. It fails when claude fails.
install_plugin() {
  if plugin_installed "$1"; then
    claude plugin update "$1" </dev/null
  else
    claude plugin install "$1" </dev/null
  fi
}

main "$@"
