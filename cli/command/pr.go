package command

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/solidtrace/cli/agentsocket"
	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/cli/review"
)

func pr(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("pr", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	title := flags.String("title", "", "the PR's title (one line)")
	description := flags.String("description", "", "the PR's description")
	recordDir := flags.String("record", "", "the folder of review record start: send the facts of its record.json for the PR gate")
	positional, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	text := dispatcherapi.PRText{Title: strings.TrimSpace(*title), Description: strings.TrimSpace(*description)}
	if len(positional) > 0 || (text.Title == "" && text.Description == "") {
		fmt.Fprintln(env.Stderr, "solidtrace pr: give --title TEXT and --description TEXT "+
			"(the first pr needs a title; a later pr changes what you give)")
		return 2
	}
	if *recordDir != "" {
		facts, err := gateFactsIn(*recordDir)
		if err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace pr: warning: %v: the call has no facts of the review record\n", err)
		}
		text.Review = facts
	}
	got, err := agentsocket.PR(ctx, env.AgentSocket, text)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace pr: %v\n", err)
		return 1
	}
	if got.Opened {
		fmt.Fprintf(env.Stdout, "Opened the PR: %s\n", got.URL)
	} else {
		fmt.Fprintf(env.Stdout, "Updated the PR: %s\n", got.URL)
	}
	return 0
}

func gateFactsIn(dir string) (*dispatcherapi.ReviewFacts, error) {
	path := filepath.Join(dir, recordFileInDir)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var record review.Record
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	facts := review.GateFacts(record)
	return &facts, nil
}
