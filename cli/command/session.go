package command

import (
	"flag"
	"strings"
)

// ClaudeSessionEnv is the environment variable in which Claude Code gives
// its Bash tool the id of the Agent session.
const ClaudeSessionEnv = "CLAUDE_CODE_SESSION_ID"

func sessionFlag(flags *flag.FlagSet) *string {
	return flags.String("session", "", "the Agent session (default: "+ClaudeSessionEnv+")")
}

func agentSessionID(flagValue string, env Env) (string, bool) {
	id := strings.TrimSpace(flagValue)
	if id == "" {
		id = strings.TrimSpace(env.ClaudeSessionID)
	}
	return id, id != ""
}

const noAgentSession = "no Agent session: run this from Claude Code, or give --session"
