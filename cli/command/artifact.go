package command

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/solidtrace/cli/agentapi"
)

var (
	artifactLimit = fmt.Sprintf("%d MiB", agentapi.MaxArtifactBytes>>20)
	htmlLimit     = fmt.Sprintf("%d MiB", agentapi.MaxHTMLArtifactBytes>>20)
	markdownLimit = fmt.Sprintf("%d MiB", agentapi.MaxMarkdownArtifactBytes>>20)
)

func artifact(ctx context.Context, args []string, env Env) int {
	if len(args) == 0 || args[0] != "add" {
		fmt.Fprintln(env.Stderr, "solidtrace artifact: give add FILE... [--caption TEXT] [--session ID]")
		return 2
	}
	flags := flag.NewFlagSet("artifact add", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	caption := flags.String("caption", "", fmt.Sprintf("the caption of each file (at most %d characters)", agentapi.MaxArtifactCaption))
	session := sessionFlag(flags)
	files, ok := parseInterspersed(flags, args[1:])
	if !ok {
		return 2
	}
	if len(files) == 0 {
		fmt.Fprintln(env.Stderr, "solidtrace artifact add: give one FILE or more")
		return 2
	}
	text := strings.TrimSpace(*caption)
	if n := utf8.RuneCountInString(text); !utf8.ValidString(text) || n > agentapi.MaxArtifactCaption {
		fmt.Fprintf(env.Stderr, "solidtrace artifact add: a caption is at most %d characters, in UTF-8; this one has %d\n",
			agentapi.MaxArtifactCaption, n)
		return 2
	}
	sessionID, ok := agentSessionID(*session, env)
	if !ok {
		fmt.Fprintln(env.Stderr, "solidtrace artifact add: "+noAgentSession)
		return 1
	}
	source := env.Source()
	creds, err := source.Credentials()
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace artifact add: %v\n", err)
		return 1
	}
	client := &agentapi.Client{IngestURL: creds.IngestURL, HTTP: env.HTTP, Tokens: source, Version: env.Version,
		Warnings: env.Stderr}
	code := 0
	for _, file := range files {
		added, err := addArtifact(ctx, client, sessionID, text, file)
		if err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace artifact add: %s: %s\n", file, artifactProblem(err))
			code = 1
			continue
		}
		link := added.URL
		if strings.HasPrefix(link, "/") {
			link = strings.TrimRight(creds.InstanceURL, "/") + link
		}
		fmt.Fprintf(env.Stdout, "%s %s %s\n", link, added.ContentType, byteSize(added.ByteSize))
	}
	return code
}

func addArtifact(ctx context.Context, client *agentapi.Client, sessionID, caption, file string) (agentapi.Artifact, error) {
	info, err := os.Stat(file)
	if err != nil {
		return agentapi.Artifact{}, err
	}
	if !info.Mode().IsRegular() {
		return agentapi.Artifact{}, errors.New("not a file")
	}
	if info.Size() > agentapi.MaxArtifactBytes {
		return agentapi.Artifact{}, fmt.Errorf("an Artifact is at most %s; this one has %d bytes", artifactLimit, info.Size())
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return agentapi.Artifact{}, err
	}
	return client.AddArtifact(ctx, sessionID, caption, data)
}

func artifactProblem(err error) string {
	var refused *agentapi.Error
	if !errors.As(err, &refused) {
		return err.Error()
	}
	switch refused.Status {
	case http.StatusNotFound:
		return "this SolidTrace server is too old for Artifacts: ask the operator to upgrade it"
	case http.StatusUnsupportedMediaType:
		return "SolidTrace keeps only PNG, JPEG, WebP and GIF images, MP4 and WebM videos, HTML pages in UTF-8 that start with <!doctype html> or <html>, and Markdown text files in UTF-8 as Artifacts"
	case http.StatusRequestEntityTooLarge:
		return cmp.Or(refused.Message, "the file is too large: an Artifact is at most "+artifactLimit)
	case http.StatusBadRequest, http.StatusForbidden:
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
