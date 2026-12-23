package command

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/solidtrace/cli/agentapi"
	"github.com/solidtrace/cli/agentsocket"
)

var (
	artifactLimit = fmt.Sprintf("%d MiB", agentapi.MaxArtifactBytes>>20)
	htmlLimit     = fmt.Sprintf("%d MiB", agentapi.MaxHTMLArtifactBytes>>20)
	markdownLimit = fmt.Sprintf("%d MiB", agentapi.MaxMarkdownArtifactBytes>>20)
)

const artifactUsage = "solidtrace artifact: give add FILE... [--caption TEXT] [--session ID], " +
	"update ID|LINK [FILE] [--caption TEXT], or delete ID|LINK..."

func artifact(ctx context.Context, args []string, env Env) int {
	if len(args) > 0 {
		switch args[0] {
		case "add":
			return addArtifacts(ctx, args[1:], env)
		case "update":
			return updateArtifact(ctx, args[1:], env)
		case "delete":
			return deleteArtifacts(ctx, args[1:], env)
		}
	}
	fmt.Fprintln(env.Stderr, artifactUsage)
	return 2
}

func addArtifacts(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("artifact add", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	caption := flags.String("caption", "", fmt.Sprintf("the caption of each file (at most %d characters)", agentapi.MaxArtifactCaption))
	session := sessionFlag(flags)
	files, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(files) == 0 {
		fmt.Fprintln(env.Stderr, "solidtrace artifact add: give one FILE or more")
		return 2
	}
	text, ok := artifactCaption("add", *caption, env)
	if !ok {
		return 2
	}
	sessionID, ok := agentSessionID(*session, env)
	if !ok {
		fmt.Fprintln(env.Stderr, "solidtrace artifact add: "+noAgentSession)
		return 1
	}
	client, links, ok := artifactClient("add", env)
	if !ok {
		return 1
	}
	code := 0
	for _, file := range files {
		data, err := readArtifactFile(file)
		var added agentapi.Artifact
		if err == nil {
			added, err = client.AddArtifact(ctx, sessionID, text, data)
		}
		if err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace artifact add: %s: %s\n", file, artifactProblem(client, err, tooOldToAdd))
			code = 1
			continue
		}
		fmt.Fprintf(env.Stdout, "%s %s %s\n", links.of(added.URL), added.ContentType, byteSize(added.ByteSize))
	}
	return code
}

func updateArtifact(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("artifact update", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	caption := flags.String("caption", "", fmt.Sprintf("the new caption (at most %d characters; \"\" removes it)", agentapi.MaxArtifactCaption))
	rest, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	captionGiven := false
	flags.Visit(func(f *flag.Flag) { captionGiven = captionGiven || f.Name == "caption" })
	if len(rest) == 0 || len(rest) > 2 || (len(rest) == 1 && !captionGiven) {
		fmt.Fprintln(env.Stderr, "solidtrace artifact update: give ID|LINK and a FILE, --caption TEXT, or both")
		return 2
	}
	id, ok := artifactIDOf(rest[0])
	if !ok {
		fmt.Fprintf(env.Stderr, "solidtrace artifact update: %q is not an Artifact id or the link that artifact add prints\n", rest[0])
		return 2
	}
	var newCaption *string
	if captionGiven {
		text, ok := artifactCaption("update", *caption, env)
		if !ok {
			return 2
		}
		newCaption = &text
	}
	var data []byte
	if len(rest) == 2 {
		var err error
		if data, err = readArtifactFile(rest[1]); err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace artifact update: %s: %s\n", rest[1], err)
			return 1
		}
	}
	client, links, ok := artifactClient("update", env)
	if !ok {
		return 1
	}
	changed, err := client.ChangeArtifact(ctx, id, newCaption, data)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace artifact update: %s: %s\n", rest[0], artifactProblem(client, err, tooOldToChange))
		return 1
	}
	fmt.Fprintf(env.Stdout, "%s %s %s\n", links.of(changed.URL), changed.ContentType, byteSize(changed.ByteSize))
	return 0
}

func deleteArtifacts(ctx context.Context, args []string, env Env) int {
	if len(args) == 0 {
		fmt.Fprintln(env.Stderr, "solidtrace artifact delete: give one ID|LINK or more")
		return 2
	}
	ids := make([]string, len(args))
	for i, arg := range args {
		id, ok := artifactIDOf(arg)
		if !ok {
			fmt.Fprintf(env.Stderr, "solidtrace artifact delete: %q is not an Artifact id or the link that artifact add prints\n", arg)
			return 2
		}
		ids[i] = id
	}
	client, links, ok := artifactClient("delete", env)
	if !ok {
		return 1
	}
	code := 0
	for i, id := range ids {
		deleted, err := client.DeleteArtifact(ctx, id)
		if err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace artifact delete: %s: %s\n", args[i], artifactProblem(client, err, tooOldToChange))
			code = 1
			continue
		}
		fmt.Fprintf(env.Stdout, "%s deleted\n", links.of(deleted.URL))
	}
	return code
}

func artifactCaption(verb, caption string, env Env) (string, bool) {
	text := strings.TrimSpace(caption)
	if n := utf8.RuneCountInString(text); !utf8.ValidString(text) || n > agentapi.MaxArtifactCaption {
		fmt.Fprintf(env.Stderr, "solidtrace artifact %s: a caption is at most %d characters, in UTF-8; this one has %d\n",
			verb, agentapi.MaxArtifactCaption, n)
		return "", false
	}
	return text, true
}

type consoleLinks struct{ instanceURL string }

func (l consoleLinks) of(link string) string {
	if strings.HasPrefix(link, "/") {
		return strings.TrimRight(l.instanceURL, "/") + link
	}
	return link
}

// artifactClient gives the client of the Artifact calls, and the links of its
// answers. In a Run, the wrapper behind the agent's socket has the token and
// gives each link as the agent can use it.
func artifactClient(verb string, env Env) (*agentapi.Client, consoleLinks, bool) {
	if env.AgentSocket != "" {
		return agentsocket.Artifacts(env.AgentSocket), consoleLinks{}, true
	}
	source := env.Source()
	creds, err := source.Credentials()
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace artifact %s: %v\n", verb, err)
		return nil, consoleLinks{}, false
	}
	client := &agentapi.Client{IngestURL: creds.IngestURL, HTTP: env.HTTP, Tokens: source, Version: env.Version,
		Warnings: env.Stderr}
	return client, consoleLinks{creds.InstanceURL}, true
}

var (
	artifactID   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	artifactPage = regexp.MustCompile(`^/[^/]+/artifacts/([^/]+)(?:/file)?/?$`)
)

func artifactIDOf(arg string) (string, bool) {
	text := strings.TrimSpace(arg)
	if strings.Contains(text, "/") {
		link, err := url.Parse(text)
		if err != nil {
			return "", false
		}
		m := artifactPage.FindStringSubmatch(link.Path)
		if m == nil {
			return "", false
		}
		text = m[1]
	}
	if !artifactID.MatchString(text) {
		return "", false
	}
	return strings.ToLower(text), true
}

func readArtifactFile(file string) ([]byte, error) {
	info, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a file")
	}
	if info.Size() == 0 {
		return nil, errors.New("the file is empty")
	}
	if info.Size() > agentapi.MaxArtifactBytes {
		return nil, fmt.Errorf("an Artifact is at most %s; this one has %d bytes", artifactLimit, info.Size())
	}
	return os.ReadFile(file)
}

const (
	tooOldToAdd    = "this SolidTrace server is too old for Artifacts: ask the operator to upgrade it"
	tooOldToChange = "this SolidTrace server is too old to change or delete Artifacts: ask the operator to upgrade it"
	tooOldFactory  = "this factory is too old for Artifacts: ask its operator to bake the agent VM image of a newer release"
)

func artifactProblem(client *agentapi.Client, err error, tooOld string) string {
	var refused *agentapi.Error
	if !errors.As(err, &refused) {
		return err.Error()
	}
	switch refused.Status {
	case http.StatusNotFound:
		// Only the client of the agent's socket has no Tokens, and a wrapper
		// that relays Artifacts gives its version on each answer.
		if client.Tokens == nil && client.ServerVersion() == "" {
			return tooOldFactory
		}
		return cmp.Or(refused.Message, tooOld)
	case http.StatusUnsupportedMediaType:
		return "SolidTrace keeps only PNG, JPEG, WebP and GIF images, MP4 and WebM videos, HTML pages in UTF-8 that start with <!doctype html> or <html>, and Markdown text files in UTF-8 as Artifacts"
	case http.StatusRequestEntityTooLarge:
		return cmp.Or(refused.Message, "the file is too large: an Artifact is at most "+artifactLimit)
	case http.StatusBadRequest, http.StatusForbidden, http.StatusConflict, http.StatusGone, http.StatusBadGateway:
		if refused.Message != "" {
			return refused.Message
		}
	}
	return err.Error()
}

func byteSize(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20-1<<9:
		return fmt.Sprintf("%d KB", (n+1<<9)>>10)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
}
