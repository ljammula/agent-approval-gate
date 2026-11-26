package mcpapi

import (
	"slices"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

// coreToolNames are the tools every agent gets.
var coreToolNames = []string{"claim_task", "finish_task", "propose", "submit_report", "list_interventions"}

// guard says which tools principal p may see and call: an agent gets the core tools and only the
// extra tools in its Allow entry; anyone else (a person, or no principal) gets none. A tool that
// is not built into p's server is neither listed nor callable.
func (s *server) guard(p gate.Principal) (core bool, extras []Tool) {
	if p.Role != gate.RoleAgent || p.ID == "" {
		return false, nil
	}
	for _, name := range s.allow[p.ID] {
		if t, ok := s.extra[name]; ok && !slices.ContainsFunc(extras, func(e Tool) bool { return e.Name == name }) {
			extras = append(extras, t)
		}
	}
	return true, extras
}
