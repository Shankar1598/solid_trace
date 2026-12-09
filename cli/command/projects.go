package command

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/solidtrace/cli/capture"
	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/cli/internal/axi"
)

// projects is 'projects list', 'projects get PROJECT' and 'projects set
// PROJECT --repository R [--folder F] [--base-branch B] [--connection C]'.
// 'projects secrets' is the Run secrets of a Project (projectSecrets).
func projects(ctx context.Context, args []string, env Env) int {
	const use = "solidtrace projects: give list, get PROJECT, set PROJECT --repository REPOSITORY, " +
		"or secrets list|set|delete PROJECT [NAME]"
	if len(args) > 0 && args[0] == "secrets" {
		return projectSecrets(ctx, args[1:], env)
	}
	if len(args) == 0 || (args[0] != "list" && args[0] != "get" && args[0] != "set") {
		fmt.Fprintln(env.Stderr, use)
		return 2
	}
	verb := args[0]
	flags := flag.NewFlagSet("projects "+verb, flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := flags.String("dispatcher", "", "the Dispatcher's URL (kept for the next commands)")
	var save dispatcherapi.SaveFactorySettings
	if verb == "set" {
		flags.StringVar(&save.Repository, "repository", "", "the repository as host/workspace/name, or its clone URL")
		flags.StringVar(&save.Folder, "folder", "", "the Project's folder in the repository (none is the root)")
		flags.StringVar(&save.BaseBranch, "base-branch", "", "the branch that Runs start from (none is the repository's default branch)")
		flags.StringVar(&save.Connection, "connection", "", "the forge connection that the Project's Runs use")
	}
	positional, ok := parseInterspersed(flags, args[1:])
	if !ok {
		return 2
	}
	if (verb == "list") != (len(positional) == 0) || len(positional) > 1 || (verb == "set" && save.Repository == "") {
		fmt.Fprintln(env.Stderr, use)
		return 2
	}
	client, err := env.dispatcher(*dispatcherURL)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace projects %s: %v\n", verb, err)
		return 1
	}
	switch verb {
	case "get":
		return getProject(ctx, client, positional[0], env)
	case "set":
		settings, err := client.SaveSettings(ctx, positional[0], save)
		if err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace projects set: %v\n", err)
			return 1
		}
		printSettings(env.Stdout, settings)
		return 0
	}
	list, err := client.Projects(ctx)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace projects list: %v\n", err)
		return 1
	}
	if len(list) == 0 {
		fmt.Fprintln(env.Stdout, "No Project has Factory settings.")
		return 0
	}
	printProjects(env.Stdout, list)
	axi.Help(env.Stdout, "Run `solidtrace projects get <project>` to show the Factory settings of one Project",
		"Run `solidtrace start --project <project> <prompt>` to start a Run")
	return 0
}

// getProject prints a Project's Factory settings and the names of its Run
// secrets. An Admin can set a Run secret on a Project that has no Factory
// settings, so it prints the names then too. A 404 on the list of a
// Project whose settings it read comes from a Dispatcher that is older
// than Run secrets: it prints the settings and says so.
func getProject(ctx context.Context, client *dispatcherapi.Client, project string, env Env) int {
	settings, settingsErr := client.Settings(ctx, project)
	secrets, secretsErr := client.RunSecrets(ctx, project)
	noSettings := isNotFound(settingsErr) && secretsErr == nil
	switch {
	case noSettings:
		fmt.Fprintf(env.Stdout, "The Project %s has no Factory settings.\n", project)
	case settingsErr != nil:
		fmt.Fprintf(env.Stderr, "solidtrace projects get: %v\n", settingsErr)
		return 1
	default:
		printSettings(env.Stdout, settings)
	}
	switch {
	case isNotFound(secretsErr):
		fmt.Fprintln(env.Stdout, "Run secrets: unknown, the Dispatcher is older than Run secrets")
		return 0
	case secretsErr != nil:
		fmt.Fprintf(env.Stderr, "solidtrace projects get: %v\n", secretsErr)
		return 1
	}
	names := make([]string, len(secrets))
	for i, s := range secrets {
		names[i] = s.Name
	}
	fmt.Fprintf(env.Stdout, "Run secrets: %s\n", orText(strings.Join(names, ", "), "none"))
	if noSettings {
		axi.Help(env.Stdout, "Run `solidtrace projects set "+project+
			" --repository <repository>` to save its Factory settings (an Admin only)")
	}
	return 0
}

func isNotFound(err error) bool {
	var answer *dispatcherapi.Error
	return errors.As(err, &answer) && answer.Status == http.StatusNotFound
}

// projectSecrets is 'projects secrets list PROJECT', 'projects secrets
// set PROJECT NAME', which reads the value from stdin, so that it is not
// in the shell's history or in the list of processes, and 'projects
// secrets delete PROJECT NAME'. No command prints a value.
func projectSecrets(ctx context.Context, args []string, env Env) int {
	const use = "solidtrace projects secrets: give list PROJECT, set PROJECT NAME with the value on stdin, " +
		"or delete PROJECT NAME"
	if len(args) == 0 || (args[0] != "list" && args[0] != "set" && args[0] != "delete") {
		fmt.Fprintln(env.Stderr, use)
		return 2
	}
	verb := args[0]
	flags := flag.NewFlagSet("projects secrets "+verb, flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := flags.String("dispatcher", "", "the Dispatcher's URL (kept for the next commands)")
	positional, ok := parseInterspersed(flags, args[1:])
	if !ok {
		return 2
	}
	if want := map[string]int{"list": 1, "set": 2, "delete": 2}[verb]; len(positional) != want {
		fmt.Fprintln(env.Stderr, use)
		return 2
	}
	client, err := env.dispatcher(*dispatcherURL)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace projects secrets %s: %v\n", verb, err)
		return 1
	}
	project := positional[0]
	switch verb {
	case "set":
		name := positional[1]
		value, err := readToken(env.Stdin)
		if errors.Is(err, errNoToken) {
			fmt.Fprintf(env.Stderr, "solidtrace projects secrets set: give the value on stdin, "+
				"such as: solidtrace projects secrets set %s %s < token-file\n", project, name)
			return 2
		}
		if err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace projects secrets set: read the value on stdin: %v\n", err)
			return 1
		}
		if err := client.SetRunSecret(ctx, project, name, value); err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace projects secrets set: %v\n", err)
			return 1
		}
		fmt.Fprintf(env.Stdout, "The Run secret %s of the Project %s is set. The Dispatcher keeps it encrypted, "+
			"and the next task Runs of the Project get it.\n", name, project)
		return 0
	case "delete":
		name := positional[1]
		if err := client.DeleteRunSecret(ctx, project, name); err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace projects secrets delete: %v\n", err)
			return 1
		}
		fmt.Fprintf(env.Stdout, "The Run secret %s of the Project %s is deleted. A running Execution keeps its value.\n",
			name, project)
		return 0
	}
	secrets, err := client.RunSecrets(ctx, project)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace projects secrets list: %v\n", err)
		return 1
	}
	if len(secrets) == 0 {
		fmt.Fprintf(env.Stdout, "The Project %s has no Run secrets.\n", project)
		axi.Help(env.Stdout, "Run `solidtrace projects secrets set "+project+" <NAME> < <file>` to set one (an Admin only)")
		return 0
	}
	rows := make([][]string, len(secrets))
	for i, s := range secrets {
		rows[i] = []string{s.Name, s.SetBy.Name, s.SetAt.UTC().Format(timeFormat)}
	}
	axi.Table(env.Stdout, "secrets", []string{"name", "set_by", "set_at"}, rows)
	return 0
}

func printSettings(out io.Writer, s dispatcherapi.FactorySettings) {
	tw := tabwriter.NewWriter(out, 0, 0, 1, ' ', 0)
	fmt.Fprintf(tw, "Project:\t%s\n", s.Project)
	fmt.Fprintf(tw, "Repository:\t%s\n", s.Repository)
	fmt.Fprintf(tw, "Folder:\t%s\n", orText(s.Folder, "the root"))
	fmt.Fprintf(tw, "Base branch:\t%s\n", orText(s.BaseBranch, "the repository's default branch"))
	fmt.Fprintf(tw, "Connection:\t%s\n", orText(s.Connection, "none"))
	fmt.Fprintf(tw, "Saved:\t%s by %s\n", s.UpdatedAt.UTC().Format(timeFormat), s.UpdatedBy.Name)
	tw.Flush()
	if s.Orphaned {
		fmt.Fprintln(out, "\nThese settings are orphaned: SolidTrace no longer has this Project.")
	}
}

func printProjects(out io.Writer, list []dispatcherapi.FactorySettings) {
	rows := make([][]string, len(list))
	for i, s := range list {
		project := s.Project
		if s.Orphaned {
			project += " (orphaned)"
		}
		rows[i] = []string{project, s.Repository, orText(s.Folder, "/"), s.BaseBranch, s.Connection}
	}
	axi.Table(out, "projects", []string{"project", "repository", "folder", "base_branch", "connection"}, rows)
}

func orText(value, none string) string {
	if value == "" {
		return none
	}
	return value
}

// connections is 'connections list', 'connections set NAME --kind
// bitbucket', which reads the token from stdin, and 'connections
// webhook-secret NAME', which reads the webhook secret from stdin, so that
// neither is in the shell's history or in the list of processes.
// 'connections add linear NAME' installs the Linear app (addLinear).
func connections(ctx context.Context, args []string, env Env) int {
	const use = "solidtrace connections: give list, set NAME --kind bitbucket with the token on stdin, " +
		"webhook-secret NAME with the webhook secret on stdin, " +
		"or add linear NAME --client-id ID with the client secret on stdin"
	if len(args) > 0 && args[0] == "add" {
		return addLinear(ctx, args[1:], env)
	}
	if len(args) == 0 || (args[0] != "list" && args[0] != "set" && args[0] != "webhook-secret") {
		fmt.Fprintln(env.Stderr, use)
		return 2
	}
	verb := args[0]
	flags := flag.NewFlagSet("connections "+verb, flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	dispatcherURL := flags.String("dispatcher", "", "the Dispatcher's URL (kept for the next commands)")
	kind := dispatcherapi.ForgeBitbucket
	if verb == "set" {
		flags.StringVar(&kind, "kind", dispatcherapi.ForgeBitbucket, "the kind of forge: bitbucket (Bitbucket Cloud)")
	}
	positional, ok := parseInterspersed(flags, args[1:])
	if !ok {
		return 2
	}
	if (verb == "list") != (len(positional) == 0) || len(positional) > 1 {
		fmt.Fprintln(env.Stderr, use)
		return 2
	}
	client, err := env.dispatcher(*dispatcherURL)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace connections %s: %v\n", verb, err)
		return 1
	}
	if verb == "set" {
		token, err := readToken(env.Stdin)
		if err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace connections set: %v\n", err)
			return 2
		}
		c, err := client.SaveConnection(ctx, positional[0], dispatcherapi.SaveConnection{Kind: kind, Token: token})
		if err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace connections set: %v\n", err)
			return 1
		}
		fmt.Fprintf(env.Stdout, "The %s connection %s is saved. The Dispatcher keeps its token encrypted.\n", c.Kind, c.Name)
		return 0
	}
	if verb == "webhook-secret" {
		secret, err := readToken(env.Stdin)
		if err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace connections webhook-secret: give the webhook secret on stdin, "+
				"such as: solidtrace connections webhook-secret NAME < secret-file\n")
			return 2
		}
		c, err := client.SaveWebhookSecret(ctx, positional[0], secret)
		if err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace connections webhook-secret: %v\n", err)
			return 1
		}
		fmt.Fprintf(env.Stdout, "The webhook secret of the connection %s is saved. The Dispatcher keeps it encrypted.\n", c.Name)
		if c.WebhookURL != "" {
			fmt.Fprintf(env.Stdout, "Its webhook URL: %s\n", c.WebhookURL)
		} else {
			fmt.Fprintln(env.Stdout, "It has no webhook URL: the Dispatcher's configuration has no public webhook URL.")
		}
		return 0
	}
	list, err := client.Connections(ctx)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace connections list: %v\n", err)
		return 1
	}
	if len(list) == 0 {
		fmt.Fprintln(env.Stdout, "No connections.")
		return 0
	}
	// A table for people, not TOON: a person copies each webhook URL from
	// it into the connection's service, so the URL stays bare.
	tw := tabwriter.NewWriter(env.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tKIND\tSAVED\tBY\tLAST WEBHOOK\tWEBHOOK URL")
	for _, c := range list {
		last, url := "-", "-"
		if c.WebhookURL != "" {
			last, url = "never", c.WebhookURL
			if !c.WebhookSecret {
				url += " (no secret)"
			}
		}
		if c.LastWebhookAt != nil {
			last = c.LastWebhookAt.UTC().Format(timeFormat)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", c.Name, c.Kind, c.UpdatedAt.UTC().Format(timeFormat), c.UpdatedBy.Name,
			last, url)
	}
	tw.Flush()
	return 0
}

// errNoToken is readToken's error when stdin has no token.
var errNoToken = errors.New("give the token on stdin, such as: solidtrace connections set NAME --kind bitbucket < token-file")

// readToken reads the first line of stdin. It gives errNoToken when there
// is no stdin or the line is empty, and an error of the read as it is.
func readToken(stdin io.Reader) (string, error) {
	if stdin == nil {
		return "", errNoToken
	}
	line, err := bufio.NewReader(io.LimitReader(stdin, 64<<10)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if token := strings.TrimSpace(line); token != "" {
		return token, nil
	}
	return "", errNoToken
}

// findProject finds the one Project whose Factory settings name a remote
// of the git repository in dir and a folder that holds dir. When the
// folders of several Projects hold dir, the deepest folder wins. It says
// what to do when not exactly one Project matches.
func findProject(ctx context.Context, client *dispatcherapi.Client, dir string) (dispatcherapi.FactorySettings, error) {
	var none dispatcherapi.FactorySettings
	if dir == "" {
		var err error
		if dir, err = os.Getwd(); err != nil {
			return none, err
		}
	}
	remotes, folder, ok, err := capture.Remotes(ctx, dir)
	if err != nil {
		return none, err
	}
	if !ok || len(remotes) == 0 {
		return none, errors.New("this folder is not in a git repository with a remote: give --project PROJECT")
	}
	list, err := client.Projects(ctx)
	if err != nil {
		return none, err
	}
	var matches []dispatcherapi.FactorySettings
	depth := -1
	for _, s := range list {
		inside := s.Folder == "" || folder == s.Folder || strings.HasPrefix(folder, s.Folder+"/")
		if s.Orphaned || !inside || !slices.Contains(remotes, s.Repository) {
			continue
		}
		d := 0
		if s.Folder != "" {
			d = strings.Count(s.Folder, "/") + 1
		}
		if d > depth {
			matches, depth = nil, d
		}
		if d == depth {
			matches = append(matches, s)
		}
	}
	where := strings.Join(remotes, ", ")
	if folder != "" {
		where = "the folder " + folder + " of " + where
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return none, fmt.Errorf("no Project has Factory settings for %s: give --project PROJECT "+
			"('solidtrace projects list' lists them)", where)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d Projects have Factory settings for %s:\n", len(matches), where)
	printProjects(&b, matches)
	b.WriteString("Give --project PROJECT")
	return none, errors.New(b.String())
}
