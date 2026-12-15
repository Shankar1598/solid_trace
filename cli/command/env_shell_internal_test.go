package command

import "testing"

func TestTheRunOfAHerdrMachineIsTheLastPartOfTheVMNameBeforeAReplacementNumber(t *testing.T) {
	for machine, want := range map[string]string{
		"env-elnyzyuzbg7rjrin":         "elnyzyuzbg7rjrin",
		"env-alice-elnyzyuzbg7rjrin":   "elnyzyuzbg7rjrin",
		"env-alice-elnyzyuzbg7rjrin-2": "elnyzyuzbg7rjrin",
		"env-elnyzyuzbg7rjrin-12":      "elnyzyuzbg7rjrin",
		"env-a1-r1":                    "r1",
		"env-2":                        "2",
		"env-alice-2-3":                "2",
		"env-":                         "",
		"env-alice-":                   "",
		"env--2":                       "",
		"envoy":                        "",
		"laptop":                       "",
		"agent-vm-x1":                  "",
	} {
		got, ok := runOfHerdrMachine(machine)
		if got != want || ok != (want != "") {
			t.Errorf("runOfHerdrMachine(%q) = %q, %v; want %q, %v", machine, got, ok, want, want != "")
		}
	}
}
