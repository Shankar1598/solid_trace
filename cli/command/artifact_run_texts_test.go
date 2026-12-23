package command_test

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"strings"
	"testing"
)

const (
	sessionsDoc = "../../docs/agent-sessions.md"
	factoryDoc  = "../../docs/factory.md"
)

// docSection gives the text of a section, with its subsections, on one line
// and with no bold marks.
func docSection(t *testing.T, path, heading string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	level := strings.IndexByte(heading, ' ')
	_, rest, found := strings.Cut(string(data), "\n"+heading+"\n")
	if !found {
		t.Fatalf("%s has no heading %q", path, heading)
	}
	next := regexp.MustCompile(fmt.Sprintf(`(?m)^#{1,%d} `, level))
	if end := next.FindStringIndex(rest); end != nil {
		rest = rest[:end[0]]
	}
	return flat(strings.ReplaceAll(rest, "**", ""))
}

func flat(text string) string { return strings.Join(strings.Fields(text), " ") }

func wantTerms(t *testing.T, where, text string, terms ...string) {
	t.Helper()
	for _, term := range terms {
		if !regexp.MustCompile(term).MatchString(text) {
			t.Errorf("%s says nothing that matches %q", where, term)
		}
	}
}

const (
	inARun       = `(?i)\bin (a|the|its|each) (task |factory )?Run\b`
	uploaderOfIt = `(?i)Admin who (made|makes) (the|that) Dispatcher's token`

	onlySignedIn = "When the CLI is signed in, a second line gives `link:`"
)

func TestTheSkillsGiveEachCauseOfAMissingRecordLink(t *testing.T) {
	step := flat(skillStep(t, openPRSkill, "Final reply"))
	where := openPRSkill + " › Final reply"
	wantTerms(t, where, step, "not signed in", inARun, "Dispatcher", "agent VM image")
	for _, old := range []string{
		onlySignedIn,
		"With no `link:` line, say that the CLI is not signed in.",
	} {
		if strings.Contains(step, old) {
			t.Errorf("%s still says %q, which is not true in a Run", where, old)
		}
	}

	wantTerms(t, updatePRSkill+" › Step 8", flat(updatePRStep(t, 8, "final reply")), "`link:`", "`open-pr`")
}

func TestHelpOfArtifactAndReviewFinalSayWhatTheyDoInARun(t *testing.T) {
	_, artifacts, _ := cli(t, "help", "artifact")
	wantTerms(t, "help artifact", flat(artifacts), inARun, "wrapper")

	_, review, _ := cli(t, "help", "review")
	_, final, _ := strings.Cut(review, "solidtrace review final FILE")
	final, _, found := strings.Cut(final, "solidtrace review models")
	if !found {
		t.Fatalf("help review has no part on review final before review models:\n%s", review)
	}
	wantTerms(t, "help review, on review final", flat(final), "link:", inARun, "(?i)sign")
}

func TestThePackageCommentOfTheAgentsSocketNamesTheArtifactCalls(t *testing.T) {
	const path = "../agentsocket/agentsocket.go"
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.PackageClauseOnly|parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	wantTerms(t, "the package comment of "+path, flat(file.Doc.Text()), "solidtrace artifact", "SolidTrace", `\bbytes\b`)
}

func TestTheDocsSayHowAnArtifactOfARunUploadsAndWhoItsUploaderIs(t *testing.T) {
	for _, c := range []struct {
		path, heading string
		terms         []string
	}{
		{sessionsDoc, "## Prove a PR with screenshots and videos: Artifacts",
			[]string{inARun, "wrapper", `(?i)\bmask(s|ed)?\b`, uploaderOfIt}},
		{sessionsDoc, "## The system prompt and the first message of a Run", []string{"`solidtrace artifact"}},
		{factoryDoc, "### 5. Make the Dispatcher's token in SolidTrace", []string{`\bArtifacts?\b`, `(?i)\bupload(er|ed by)\b`}},
		{factoryDoc, "## Operate", []string{"`solidtrace artifact", "Review record"}},
	} {
		wantTerms(t, c.path+" › "+c.heading, docSection(t, c.path, c.heading), c.terms...)
	}
	const records = "## Record what each review found: the review skills"
	if strings.Contains(docSection(t, sessionsDoc, records), onlySignedIn) {
		t.Errorf("%s › %s still says %q, which is not true in a Run", sessionsDoc, records, onlySignedIn)
	}
}
