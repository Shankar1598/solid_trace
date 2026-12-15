package fakeharness

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

func interactive(f flags, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	cwd, _ := os.Getwd()
	h := &harness{flags: f, cwd: cwd, out: stdout}
	if err := h.openTranscript(getenv); err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return 1
	}
	defer h.transcript.Close()
	tools := []any{}
	for _, t := range []string{"Bash", "Edit", "Read", "AskUserQuestion"} {
		if !f.disallowed[t] {
			tools = append(tools, t)
		}
	}
	plugins, _ := inlinePlugins(f.pluginDirs)
	h.write(map[string]any{"type": "system", "subtype": "init", "form": "interactive", "session_id": h.sessionID,
		"cwd": cwd, "permissionMode": f.permissionMode, "tools": tools, "resumed": f.resume != "",
		"mcp_servers": mcpServers(f.mcpConfig), "plugins": plugins,
		// The real Claude Code shows none of these: a test reads them.
		"model": f.model, "effort": f.effort, "append_system_prompt": f.systemPrompt})
	screen := func(text string) {
		h.outMu.Lock()
		defer h.outMu.Unlock()
		fmt.Fprintln(stdout, text)
	}
	turn := func(line string, typed bool) bool {
		switch {
		case typed && line == "/exit":
			return false
		case typed && strings.HasPrefix(line, "!"):
			cmd := exec.Command("sh", "-c", line[1:])
			cmd.Dir = cwd
			cmd.Env = h.stepEnv()
			out, err := cmd.CombinedOutput()
			screen(strings.TrimRight(string(out), "\n"))
			if err != nil {
				screen("exit: " + err.Error())
			}
		default:
			id := newUUID()
			h.writeTranscript(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": line},
				"uuid": id})
			h.writeTranscript(map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant",
				"content": []any{map[string]any{"type": "text", "text": "Done."}}}, "uuid": newUUID()})
			screen("Done.")
		}
		for refusals := 0; refusals < maxStopRefusals; refusals++ {
			reason, refused := h.runStopHooks(refusals > 0, stderr)
			if !refused {
				break
			}
			screen("Stop hook feedback:\n" + reason)
			h.writeTranscript(map[string]any{"type": "user", "isMeta": true, "message": map[string]any{"role": "user",
				"content": "Stop hook feedback:\n" + reason}, "uuid": newUUID()})
		}
		return true
	}
	if f.prompt != "" {
		turn(f.prompt, false)
	}
	sc := bufio.NewScanner(stdin)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); line != "" && !turn(line, true) {
			return 0
		}
	}
	return 0
}

func mcpServers(file string) []any {
	servers := []any{}
	if file == "" {
		return servers
	}
	var config struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	b, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(b, &config)
	}
	if err != nil {
		return append(servers, map[string]any{"name": file, "status": "failed"})
	}
	for name := range config.MCPServers {
		servers = append(servers, map[string]any{"name": name, "status": "connected"})
	}
	return servers
}
