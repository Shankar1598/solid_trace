package logtransform

import (
	"strings"

	"github.com/solidtrace/event_store/vrl"
)

const MaxProgramBytes = 64 << 10

func empty(program string) bool {
	return strings.TrimSpace(program) == ""
}

func isError(d vrl.Diagnostic) bool {
	return d.Severity == "error" || d.Severity == "bug"
}

type Problem struct {
	Message string `json:"message"`
	Code    int    `json:"code"`
	Start   int    `json:"start"`
	End     int    `json:"end"`
	Text    string `json:"text"`
}

type Check struct {
	Errors   []Problem `json:"errors"`
	Warnings []Problem `json:"warnings"`
}

func CheckProgram(program string) Check {
	compiled, check := compile(program)
	if compiled != nil {
		compiled.Free()
	}
	return check
}

func compile(program string) (*vrl.Program, Check) {
	check := Check{Errors: []Problem{}, Warnings: []Problem{}}
	if len(program) > MaxProgramBytes {
		message := "the program is over 64 KB"
		check.Errors = append(check.Errors, Problem{
			Message: message,
			Start:   len(cut(program, MaxProgramBytes)),
			End:     len(program),
			Text:    "error: " + message,
		})
		return nil, check
	}
	compiled, diagnostics := vrl.Compile(program)
	for _, d := range diagnostics {
		p := problem(d)
		if isError(d) {
			check.Errors = append(check.Errors, p)
		} else {
			check.Warnings = append(check.Warnings, p)
		}
	}
	return compiled, check
}

func problem(d vrl.Diagnostic) Problem {
	p := Problem{Message: d.Message, Code: d.Code, Text: d.Formatted}
	if p.Text == "" {
		p.Text = d.Message
	}
	for i, label := range d.Labels {
		if label.Primary || i == 0 {
			p.Start, p.End = label.Start, label.End
		}
		if label.Primary {
			break
		}
	}
	return p
}
