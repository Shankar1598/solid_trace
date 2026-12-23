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

// docSection gives the text of a section, with its subsections, with no bold
// marks.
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
	return strings.ReplaceAll(rest, "**", "")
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

// clauses cuts a text at the ends of its sentences and at its semicolons.
func clauses(text string) []string {
	return regexp.MustCompile(`[.;] `).Split(flat(text), -1)
}

func paragraphs(text string) []string {
	units := strings.Split(text, "\n\n")
	for i := range units {
		units[i] = flat(units[i])
	}
	return units
}

func matchesAll(text string, terms ...string) bool {
	for _, term := range terms {
		if !regexp.MustCompile(term).MatchString(text) {
			return false
		}
	}
	return true
}

func wantInOne(t *testing.T, where string, units []string, terms ...string) {
	t.Helper()
	for _, unit := range units {
		if matchesAll(unit, terms...) {
			return
		}
	}
	t.Errorf("%s has no one part that matches all of %q", where, terms)
}

// causesByTheSocket checks that each cause of a missing link: line goes with
// the state of the agent's socket: a take-over's second terminal is in a Run
// and has none.
func causesByTheSocket(t *testing.T, where, text string) {
	t.Helper()
	wantTerms(t, where, text, "SOLIDTRACE_AGENT_SOCKET")
	for _, c := range []struct{ cause, socket string }{
		{tooOld, socketSet},
		{signedIn, socketNotSet},
	} {
		wantTerms(t, where, text, c.cause)
		for _, clause := range clauses(text) {
			if matchesAll(clause, c.cause) && !matchesAll(clause, c.socket) {
				t.Errorf("%s gives a cause %q with no %q in the same sentence: %q", where, c.cause, c.socket, clause)
			}
		}
	}
}

const (
	inARun       = `(?i)\bin (a|the|its|each) (task |factory )?Run\b`
	outsideARun  = `(?i)\boutside (a|the) (task |factory )?Run\b`
	uploaderOfIt = `(?i)Admin who (made|makes) (the|that) Dispatcher's token`
	noSignIn     = `(?i)\bno sign-in\b|\bwithout a sign-in\b|\bnot need a sign-in\b`
	signedIn     = `(?i)\bsigned in\b`
	tooOld       = `(?i)\btoo old\b`
	socketSet    = "(?i)\\bis set\\b|SOLIDTRACE_AGENT_SOCKET`? set\\b|\\b(with|has) `?SOLIDTRACE_AGENT_SOCKET"
	socketNotSet = "(?i)\\b(not|isn't) set\\b|\\bunset\\b|\\bwithout (it\\b|`?SOLIDTRACE_AGENT_SOCKET)" +
		"|\\bwithout the variable\\b|\\b(with|has) no `?SOLIDTRACE_AGENT_SOCKET|\\botherwise\\b"

	onlySignedIn = "When the CLI is signed in, a second line gives `link:`"
)

func TestTheSkillsGiveEachCauseOfAMissingRecordLink(t *testing.T) {
	raw := skillStep(t, openPRSkill, "Final reply")
	step := flat(raw)
	where := openPRSkill + " › Final reply"
	record, _, found := strings.Cut(raw, "**The PR.**")
	proof := regexp.MustCompile(`(?ms)^\d+\. \*\*Proof\b.*?(?:^\d+\. |\z)`).FindString(raw)
	if !found || proof == "" {
		t.Fatalf("%s has no item **The PR.** or no item **Proof.**", where)
	}
	causesByTheSocket(t, where+", before the final reply", record)
	causesByTheSocket(t, where+" › Proof", proof)
	wantInOne(t, where+" › Proof", clauses(proof), tooOld, "Dispatcher", "agent VM image")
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

func reviewFinalHelp(t *testing.T) string {
	t.Helper()
	_, review, _ := cli(t, "help", "review")
	_, final, _ := strings.Cut(review, "solidtrace review final FILE")
	final, _, found := strings.Cut(final, "solidtrace review models")
	if !found {
		t.Fatalf("help review has no part on review final before review models:\n%s", review)
	}
	return final
}

func TestHelpOfArtifactAndReviewFinalSayWhatTheyDoInARun(t *testing.T) {
	_, artifacts, _ := cli(t, "help", "artifact")
	wantTerms(t, "help artifact", flat(artifacts), "wrapper")
	wantInOne(t, "help artifact", clauses(artifacts), inARun, noSignIn)
	wantInOne(t, "help artifact", clauses(artifacts), `(?i)\bupload`, uploaderOfIt)

	final := reviewFinalHelp(t)
	wantTerms(t, "help review, on review final", flat(final), "link:", inARun, noSignIn)
	wantInOne(t, "help review, on review final", clauses(final), tooOld, "Dispatcher", "agent VM image")
}

func TestHelpOfArtifactSaysThatACommandUnderCheckNeedsASignIn(t *testing.T) {
	_, artifacts, _ := cli(t, "help", "artifact")
	wantInOne(t, "help artifact", clauses(artifacts), `solidtrace check\b`,
		`(?i)\bexcept\b|\bbut not\b|\bnot (so )?(under|in|for|by|with)\b|\bother than\b|\bnot work\b`+
			`|\b(needs?|uses?) a sign-in\b|`+signedIn+`|\bno (agent's )?socket\b`)
}

func TestHelpAndDocsGiveTheCauseOfAMissingRecordLinkByTheAgentsSocket(t *testing.T) {
	causesByTheSocket(t, "help review, on review final", reviewFinalHelp(t))
	const records = "## Record what each review found: the review skills"
	causesByTheSocket(t, sessionsDoc+" › "+records, docSection(t, sessionsDoc, records))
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
		wantTerms(t, c.path+" › "+c.heading, flat(docSection(t, c.path, c.heading)), c.terms...)
	}
	const records = "## Record what each review found: the review skills"
	section := docSection(t, sessionsDoc, records)
	if strings.Contains(flat(section), onlySignedIn) {
		t.Errorf("%s › %s still says %q, which is not true in a Run", sessionsDoc, records, onlySignedIn)
	}
	where := sessionsDoc + " › " + records
	wantInOne(t, where, clauses(section), `(?i)\b(link|line)\b`, signedIn, outsideARun+"|"+socketNotSet)
	wantInOne(t, where, clauses(section), inARun+"|"+socketSet, noSignIn)
	wantInOne(t, where, clauses(section), tooOld, "Dispatcher", "agent VM image")
}

func TestTheDocsNameEachCommandOfARunThatHasNoAgentsSocket(t *testing.T) {
	const heading = "### Artifacts from a task Run"
	wantInOne(t, sessionsDoc+" › "+heading, paragraphs(docSection(t, sessionsDoc, heading)),
		"setup command", "(?i)\\b(each|every|any|all)\\b[^.;]*`solidtrace check|`solidtrace check \\[?COMMAND",
		`(?i)\bsign[- ]in\b|`+signedIn)
}
