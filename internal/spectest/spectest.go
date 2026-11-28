// Package spectest checks an agent's spec.yaml against the app.Agent its Go module declares.
package spectest

import (
	"os"
	"slices"
	"testing"

	"github.com/ljammula/agent-approval-gate/core/app"
	"gopkg.in/yaml.v3"
)

type spec struct {
	Owns  []string `yaml:"owns"`
	Kinds []string `yaml:"kinds"`
	Tools []string `yaml:"tools"`
}

// AssertMatches fails t unless the spec at path lists the same owns, kinds and tools as agent.
func AssertMatches(t *testing.T, path string, agent app.Agent) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s spec
	if err := yaml.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	kinds := make([]string, len(agent.Kinds))
	for i, k := range agent.Kinds {
		kinds[i] = string(k)
	}
	same(t, "owns", s.Owns, agent.Owns)
	same(t, "kinds", s.Kinds, kinds)
	same(t, "tools", s.Tools, agent.Tools)
}

func same(t *testing.T, field string, spec, code []string) {
	t.Helper()
	a, b := slices.Sorted(slices.Values(spec)), slices.Sorted(slices.Values(code))
	if !slices.Equal(a, b) {
		t.Errorf("%s: spec.yaml %v differs from module %v", field, a, b)
	}
}
