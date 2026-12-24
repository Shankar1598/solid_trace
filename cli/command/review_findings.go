package command

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/solidtrace/cli/review"
)

func reviewFindings(args []string, env Env) int {
	flags := flag.NewFlagSet("review findings", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	bugs := flags.Bool("bugs", false, "give only the findings that a test can show")
	paths, ok := parseInterspersed(flags, args)
	if !ok {
		return 2
	}
	if len(paths) == 0 {
		fmt.Fprintln(env.Stderr, "solidtrace review findings: give the file of a reviewer, or a block that review block --save wrote (one or more)")
		return 2
	}
	var out string
	code := 0
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(env.Stderr, "solidtrace review findings: %v\n", err)
			code = 1
			continue
		}
		text, problems := review.FindingsText(data, *bugs)
		for _, p := range problems {
			fmt.Fprintf(env.Stderr, "solidtrace review findings: %s: %s\n", path, p)
			code = 1
		}
		out += text
	}
	if code != 0 {
		return code
	}
	if _, err := io.WriteString(env.Stdout, out); err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace review findings: %v\n", err)
		return 1
	}
	return 0
}
