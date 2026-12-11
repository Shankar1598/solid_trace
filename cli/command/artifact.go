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
	client, consoleURL, ok := artifactClient("add", env)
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
			fmt.Fprintf(env.Stderr, "solidtrace artifact add: %s: %s\n", file, artifactProblem(err, tooOldToAdd))
			code = 1
			continue
		}
		fmt.Fprintf(env.Stdout, "%s %s %s\n", consoleURL(added.URL), added.ContentType, byteSize(added.ByteSize))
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
	client, consoleURL, ok := artifactClient("update", env)
	if !ok {
		return 1
	}
	changed, err := client.ChangeArtifact(ctx, id, newCaption, data)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace artifact update: %s: %s\n", rest[0], artifactProblem(err, tooOldToChange))
		return 1
	}
	fmt.Fprintf(env.Stdout, "%s %s %s\n", consoleURL(changed.URL), changed.ContentType, byteSize(changed.ByteSize))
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
	client, consoleURL, ok := artifactClient("delete", env)
	if !ok {
		return 1
	}
	code := 0
	for i, id := range ids {
		deleted, err := client.DeleteArtifact(ctx, id)
		if err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace artifact delete: %s: %s\n", args[i], artifactProblem(err, tooOldToChange))
			code = 1
			continue
		}
		fmt.Fprintf(env.Stdout, "%s deleted\n", consoleURL(deleted.URL))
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

// artifactClient also gives the function that joins a link with no host,
// from a server with no Console URL, to the Console of the sign-in.
func artifactClient(verb string, env Env) (*agentapi.Client, func(string) string, bool) {
	source := env.Source()
	creds, err := source.Credentials()
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace artifact %s: %v\n", verb, err)
		return nil, nil, false
	}
	client := &agentapi.Client{IngestURL: creds.IngestURL, HTTP: env.HTTP, Tokens: source, Version: env.Version,
		Warnings: env.Stderr}
	consoleURL := func(link string) string {
		if strings.HasPrefix(link, "/") {
			return strings.TrimRight(creds.InstanceURL, "/") + link
		}
		return link
	}
	return client, consoleURL, true
}

var (
	artifactID   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	artifactPage = regexp.MustCompile(`^/[^/]+/artifacts/([^/]+)(?:/file)?/?$`)
)

// artifactIDOf takes an Artifact's id, or the link to its page in Console
// that artifact add prints.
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
)

// A 404 with no message is a server with no such route.
func artifactProblem(err error, tooOld string) string {
	var refused *agentapi.Error
	if !errors.As(err, &refused) {
		return err.Error()
	}
	switch refused.Status {
	case http.StatusNotFound:
		return cmp.Or(refused.Message, tooOld)
	case http.StatusUnsupportedMediaType:
		return "SolidTrace keeps only PNG, JPEG, WebP and GIF images, MP4 and WebM videos, HTML pages in UTF-8 that start with <!doctype html> or <html>, and Markdown text files in UTF-8 as Artifacts"
	case http.StatusRequestEntityTooLarge:
		return cmp.Or(refused.Message, "the file is too large: an Artifact is at most "+artifactLimit)
	case http.StatusBadRequest, http.StatusForbidden, http.StatusConflict, http.StatusGone:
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
