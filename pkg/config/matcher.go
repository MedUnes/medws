package config

import (
	"path/filepath"
)

// ConditionMatcher evaluates hook conditions against the current deployment context.
type ConditionMatcher struct {
	env  string // Current environment (from ComputedEnv.Env)
	node string // Current node hostname
}

// NewConditionMatcher creates a matcher for the given deployment context.
func NewConditionMatcher(env ComputedEnv) *ConditionMatcher {
	return &ConditionMatcher{
		env:  env.Env,
		node: env.Node,
	}
}

// ShouldRun evaluates whether a hook should execute based on its conditions.
//
// Condition logic:
//   - Empty condition = always run
//   - "*" = always run
//   - Glob pattern = match against context
//
// All specified conditions must match (AND logic).
func (m *ConditionMatcher) ShouldRun(conditions Conditions) bool {
	// Check environment condition
	if !m.matchPattern(conditions.Environment, m.env) {
		return false
	}

	// Check node condition
	if !m.matchPattern(conditions.Node, m.node) {
		return false
	}

	return true
}

// matchPattern evaluates a glob pattern against a value.
// Empty pattern or "*" always matches.
func (m *ConditionMatcher) matchPattern(pattern, value string) bool {
	// Empty pattern = no condition = always run
	if pattern == "" {
		return true
	}

	// Wildcard = always run
	if pattern == "*" {
		return true
	}

	// Use filepath.Match for glob matching
	// This supports patterns like "*review*", "staging", "vm?.example.com"
	matched, err := filepath.Match(pattern, value)
	if err != nil {
		// Invalid pattern - log and return false for safety
		return false
	}

	return matched
}

// FilterHooks returns only the hooks that should run in the current context.
func (m *ConditionMatcher) FilterHooks(hooks []Hook) []Hook {
	var filtered []Hook
	for _, h := range hooks {
		if m.ShouldRun(h.Conditions) {
			filtered = append(filtered, h)
		}
	}
	return filtered
}
