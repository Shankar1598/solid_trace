package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/solidtrace/cli/consoleapi"
	"github.com/solidtrace/cli/internal/axi"
)

const maxSecretBytes = 64 << 10

type settingRow struct {
	Key          string           `json:"key"`
	Scope        string           `json:"scope"`
	Type         string           `json:"type"`
	Description  string           `json:"description"`
	Role         string           `json:"role"`
	CanChange    bool             `json:"can_change"`
	NeedsConfirm bool             `json:"needs_confirm"`
	Min          *int             `json:"min"`
	Max          *int             `json:"max"`
	Nullable     bool             `json:"nullable"`
	Value        any              `json:"value"`
	SecretState  string           `json:"secret_state"`
	Choices      []map[string]any `json:"choices"`
}

func settings(ctx context.Context, args []string, env Env) int {
	if len(args) > 0 {
		switch args[0] {
		case "list":
			return listSettings(ctx, args[1:], env)
		case "get":
			return getSetting(ctx, args[1:], env)
		case "set":
			return setSetting(ctx, args[1:], env)
		case "history":
			return settingsHistory(ctx, args[1:], env)
		case "test-email":
			return testEmail(ctx, args[1:], env)
		}
	}
	return wrongCall(env, "settings")
}

func consoleClient(verb string, env Env) (*consoleapi.Client, bool) {
	source := env.Source()
	creds, err := source.Credentials()
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace %s: %v\n", verb, err)
		return nil, false
	}
	return &consoleapi.Client{ConsoleURL: creds.InstanceURL, HTTP: env.HTTP, Tokens: source, Version: env.Version}, true
}

// consoleText is a tool's text for the command line: the tool says
// "confirmed: true", and the command says --confirm.
func consoleText(text string) string {
	return strings.ReplaceAll(text, "confirmed: true", "--confirm")
}

func callConsole(ctx context.Context, verb string, client *consoleapi.Client, operation string, arguments map[string]any, env Env) (consoleapi.Answer, bool) {
	answer, err := client.Call(ctx, operation, arguments)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace %s: %v\n", verb, err)
		return answer, false
	}
	if answer.Failed {
		fmt.Fprintf(env.Stderr, "solidtrace %s: %s\n", verb, consoleText(answer.Text))
		return answer, false
	}
	return answer, true
}

func listSettings(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("settings list", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	scope := flags.String("scope", "", "only this scope: organization, agent_sessions or instance")
	rest, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(rest) > 0 {
		return wrongCall(env, "settings")
	}
	client, ok := consoleClient("settings list", env)
	if !ok {
		return 1
	}
	arguments := map[string]any{}
	if *scope != "" {
		arguments["scope"] = *scope
	}
	answer, ok := callConsole(ctx, "settings list", client, "list", arguments, env)
	if !ok {
		return 1
	}
	var list struct {
		Organization string       `json:"organization"`
		Settings     []settingRow `json:"settings"`
	}
	if err := answer.JSON(&list); err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace settings list: read the answer of Console: %v\n", err)
		return 1
	}
	axi.Field(env.Stdout, "organization", list.Organization)
	rows := make([][]string, len(list.Settings))
	for i, s := range list.Settings {
		rows[i] = []string{s.Key, s.Type, settingValue(s), yesNo(s.CanChange)}
	}
	axi.Table(env.Stdout, "settings", []string{"key", "type", "value", "can_change"}, rows)
	axi.Help(env.Stdout, "Run `solidtrace settings get <key>` to read one setting with its description",
		"Run `solidtrace settings set <key> <value>` to change one",
		"Run `solidtrace settings list --scope instance` to see the install's settings (an instance admin only)")
	return 0
}

func getSetting(ctx context.Context, args []string, env Env) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return wrongCall(env, "settings")
	}
	client, ok := consoleClient("settings get", env)
	if !ok {
		return 1
	}
	row, answer, ok := fetchSetting(ctx, "settings get", client, args[0], env)
	if !ok {
		return 1
	}
	printSetting(env, row, answer.Link)
	if row.CanChange {
		axi.Help(env.Stdout, "Run `solidtrace settings set "+row.Key+" <value>` to change it")
	}
	return 0
}

func fetchSetting(ctx context.Context, verb string, client *consoleapi.Client, key string, env Env) (settingRow, consoleapi.Answer, bool) {
	answer, ok := callConsole(ctx, verb, client, "list", map[string]any{"key": key}, env)
	if !ok {
		return settingRow{}, answer, false
	}
	var list struct {
		Settings []settingRow `json:"settings"`
	}
	if err := answer.JSON(&list); err != nil || len(list.Settings) != 1 {
		fmt.Fprintf(env.Stderr, "solidtrace %s: Console did not answer the setting %s\n", verb, key)
		return settingRow{}, answer, false
	}
	return list.Settings[0], answer, true
}

func printSetting(env Env, row settingRow, link string) {
	w := env.Stdout
	axi.Field(w, "key", row.Key)
	axi.Field(w, "type", row.Type)
	if row.SecretState != "" {
		axi.Field(w, "secret", row.SecretState)
	} else {
		axi.Field(w, "value", settingValue(row))
	}
	axi.Field(w, "can_change", yesNo(row.CanChange))
	axi.Field(w, "needs_confirm", yesNo(row.NeedsConfirm))
	axi.Field(w, "role", row.Role)
	if row.Min != nil {
		axi.Field(w, "min", strconv.Itoa(*row.Min))
	}
	if row.Max != nil {
		axi.Field(w, "max", strconv.Itoa(*row.Max))
	}
	axi.Field(w, "description", row.Description)
	if len(row.Choices) > 0 {
		choices := make([][]string, len(row.Choices))
		for i, c := range row.Choices {
			choices[i] = []string{fmt.Sprint(c["id"]), fmt.Sprint(c["name"]), fmt.Sprint(c["provider"])}
		}
		axi.Table(w, "choices", []string{"id", "name", "provider"}, choices)
	}
	if link != "" {
		axi.Field(w, "page", link)
	}
}

func settingValue(row settingRow) string {
	if row.SecretState != "" {
		return "<" + row.SecretState + ">"
	}
	switch v := row.Value.(type) {
	case nil:
		return ""
	case string:
		return v
	case bool:
		return strconv.FormatBool(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case []any:
		items := make([]string, len(v))
		for i, item := range v {
			items[i] = fmt.Sprint(item)
		}
		return strings.Join(items, ", ")
	}
	return fmt.Sprint(row.Value)
}

func setSetting(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("settings set", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	confirm := flags.Bool("confirm", false, "the person said yes to the capture notice, or to the loss of Passkeys")
	unset := flags.Bool("unset", false, "remove a secret, clear a setting, or empty a list")
	fromStdin := flags.Bool("stdin", false, "read a secret from stdin, not from a prompt")
	rest, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(rest) == 0 {
		return wrongCall(env, "settings")
	}
	key, values := rest[0], rest[1:]
	client, ok := consoleClient("settings set", env)
	if !ok {
		return 1
	}
	row, _, ok := fetchSetting(ctx, "settings set", client, key, env)
	if !ok {
		return 1
	}
	value, code := settingInput(ctx, row, values, *unset, *fromStdin, env)
	if code != 0 {
		return code
	}
	answer, ok := callConsole(ctx, "settings set", client, "update", map[string]any{"key": key, "value": value, "confirmed": *confirm}, env)
	if !ok {
		if row.NeedsConfirm && !*confirm {
			axi.Help(env.Stderr, "Show the notice to the person. Run the command again with --confirm only when they say yes")
		}
		return 1
	}
	var saved struct {
		Setting settingRow `json:"setting"`
		Notes   []string   `json:"notes"`
	}
	if err := answer.JSON(&saved); err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace settings set: read the answer of Console: %v\n", err)
		return 1
	}
	axi.Field(env.Stdout, "saved", key)
	if saved.Setting.SecretState != "" {
		axi.Field(env.Stdout, "secret", saved.Setting.SecretState)
	} else {
		axi.Field(env.Stdout, "value", settingValue(saved.Setting))
	}
	if len(saved.Notes) > 0 {
		axi.Lines(env.Stdout, "notes", saved.Notes...)
	}
	if answer.Link != "" {
		axi.Field(env.Stdout, "page", answer.Link)
	}
	axi.Help(env.Stdout, "Run `solidtrace settings get "+key+"` to read it again")
	return 0
}

// settingInput is the value to send for row: a secret never comes from the
// arguments, as a process list and the shell history show them.
func settingInput(ctx context.Context, row settingRow, values []string, unset, fromStdin bool, env Env) (any, int) {
	switch {
	case unset && len(values) > 0:
		fmt.Fprintln(env.Stderr, "solidtrace settings set: --unset takes no VALUE")
		return nil, 2
	case unset:
		return nil, 0
	case row.Type == "secret":
		if len(values) > 0 {
			fmt.Fprintf(env.Stderr, "solidtrace settings set: %s is a secret, so give no VALUE: run the command with no VALUE and type it "+
				"at the prompt, or send it on stdin with --stdin\n", row.Key)
			return nil, 2
		}
		secret, err := readSecret(ctx, row.Key, fromStdin, env)
		if err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace settings set: %v\n", err)
			return nil, 1
		}
		return secret, 0
	case row.Type == "string_list":
		if len(values) == 0 {
			fmt.Fprintln(env.Stderr, "solidtrace settings set: give each entry as a VALUE, or one empty VALUE (\"\") for an empty list")
			return nil, 2
		}
		if len(values) == 1 && values[0] == "" {
			return []string{}, 0
		}
		return values, 0
	case len(values) != 1:
		fmt.Fprintln(env.Stderr, "solidtrace settings set: give one VALUE, or --unset")
		return nil, 2
	}
	return values[0], 0
}

func readSecret(ctx context.Context, key string, fromStdin bool, env Env) (string, error) {
	if !fromStdin && env.OpenTerminal != nil {
		if term, err := env.OpenTerminal(); err == nil {
			defer term.Close()
			fmt.Fprintf(term, "%s (hidden): ", key)
			line, err := term.ReadLine(ctx, true)
			if err != nil {
				return "", err
			}
			return nonEmptySecret(line)
		}
	}
	if env.Stdin == nil {
		return "", errors.New("no terminal and no stdin: run it in a terminal, or send the secret on stdin")
	}
	data, err := io.ReadAll(io.LimitReader(env.Stdin, maxSecretBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxSecretBytes {
		return "", fmt.Errorf("the secret is longer than %d KiB", maxSecretBytes>>10)
	}
	return nonEmptySecret(strings.TrimRight(string(data), "\r\n"))
}

func nonEmptySecret(secret string) (string, error) {
	if strings.TrimSpace(secret) == "" {
		return "", errors.New("the secret is empty: type it at the prompt, or send it on stdin")
	}
	return secret, nil
}

func settingsHistory(ctx context.Context, args []string, env Env) int {
	if len(args) > 0 {
		return wrongCall(env, "settings")
	}
	client, ok := consoleClient("settings history", env)
	if !ok {
		return 1
	}
	answer, ok := callConsole(ctx, "settings history", client, "history", map[string]any{}, env)
	if !ok {
		return 1
	}
	var history struct {
		Organization  string `json:"organization"`
		Confirmations []struct {
			User    *string  `json:"user"`
			At      string   `json:"at"`
			Entries []string `json:"entries"`
		} `json:"confirmations"`
	}
	if err := answer.JSON(&history); err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace settings history: read the answer of Console: %v\n", err)
		return 1
	}
	axi.Field(env.Stdout, "organization", history.Organization)
	rows := make([][]string, len(history.Confirmations))
	for i, c := range history.Confirmations {
		who := "A removed user"
		if c.User != nil {
			who = *c.User
		}
		rows[i] = []string{c.At, who, strings.Join(c.Entries, ", ")}
	}
	axi.Table(env.Stdout, "confirmations", []string{"when", "who", "repositories"}, rows)
	axi.Help(env.Stdout, "Run `solidtrace settings get agent_sessions.captured_repositories` to see the repositories that upload")
	return 0
}

func testEmail(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("settings test-email", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	to := flags.String("to", "", "who gets it (your own email when left out)")
	rest, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(rest) > 0 {
		return wrongCall(env, "settings")
	}
	client, ok := consoleClient("settings test-email", env)
	if !ok {
		return 1
	}
	arguments := map[string]any{}
	if *to != "" {
		arguments["to"] = *to
	}
	answer, ok := callConsole(ctx, "settings test-email", client, "test_email", arguments, env)
	if !ok {
		return 1
	}
	var sent struct {
		Sent bool   `json:"sent"`
		To   string `json:"to"`
	}
	if err := answer.JSON(&sent); err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace settings test-email: read the answer of Console: %v\n", err)
		return 1
	}
	axi.Field(env.Stdout, "sent", yesNo(sent.Sent))
	axi.Field(env.Stdout, "to", sent.To)
	return 0
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
