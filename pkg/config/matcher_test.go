package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestConditionMatcher_ShouldRun(t *testing.T) {
	tests := []struct {
		name       string
		env        string
		node       string
		conditions Conditions
		want       bool
	}{
		{
			name: "empty conditions - always run",
			env:  "review",
			node: "vm1",
			conditions: Conditions{
				Environment: "",
				Node:        "",
			},
			want: true,
		},
		{
			name: "wildcard environment",
			env:  "review",
			node: "vm1",
			conditions: Conditions{
				Environment: "*",
			},
			want: true,
		},
		{
			name: "glob match review",
			env:  "review",
			node: "vm1",
			conditions: Conditions{
				Environment: "*review*",
			},
			want: true,
		},
		{
			name: "exact match",
			env:  "staging",
			node: "vm1",
			conditions: Conditions{
				Environment: "staging",
			},
			want: true,
		},
		{
			name: "no match",
			env:  "production",
			node: "vm1",
			conditions: Conditions{
				Environment: "*review*",
			},
			want: false,
		},
		{
			name: "node condition match",
			env:  "review",
			node: "vm1.example.com",
			conditions: Conditions{
				Node: "vm1*",
			},
			want: true,
		},
		{
			name: "node condition no match",
			env:  "review",
			node: "vm2.example.com",
			conditions: Conditions{
				Node: "vm1*",
			},
			want: false,
		},
		{
			name: "both conditions must match",
			env:  "review",
			node: "vm1.example.com",
			conditions: Conditions{
				Environment: "*review*",
				Node:        "vm1*",
			},
			want: true,
		},
		{
			name: "one condition fails",
			env:  "production",
			node: "vm1.example.com",
			conditions: Conditions{
				Environment: "*review*",
				Node:        "vm1*",
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := ComputedEnv{
				Env:  tt.env,
				Node: tt.node,
			}
			matcher := NewConditionMatcher(env)
			got := matcher.ShouldRun(tt.conditions)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestConditionMatcher_FilterHooks(t *testing.T) {
	hooks := []Hook{
		{
			Name:      "Always run",
			Container: "app",
			Command:   []string{"echo", "always"},
			Conditions: Conditions{
				Environment: "",
			},
		},
		{
			Name:      "Review only",
			Container: "app",
			Command:   []string{"php", "artisan", "migrate"},
			Conditions: Conditions{
				Environment: "*review*",
			},
		},
		{
			Name:      "Production only",
			Container: "app",
			Command:   []string{"php", "artisan", "cache:clear"},
			Conditions: Conditions{
				Environment: "production",
			},
		},
	}

	t.Run("review environment", func(t *testing.T) {
		env := ComputedEnv{Env: "review", Node: "vm1"}
		matcher := NewConditionMatcher(env)
		filtered := matcher.FilterHooks(hooks)

		assert.Len(t, filtered, 2)
		assert.Equal(t, "Always run", filtered[0].Name)
		assert.Equal(t, "Review only", filtered[1].Name)
	})

	t.Run("production environment", func(t *testing.T) {
		env := ComputedEnv{Env: "production", Node: "vm1"}
		matcher := NewConditionMatcher(env)
		filtered := matcher.FilterHooks(hooks)

		assert.Len(t, filtered, 2)
		assert.Equal(t, "Always run", filtered[0].Name)
		assert.Equal(t, "Production only", filtered[1].Name)
	})

	t.Run("staging environment", func(t *testing.T) {
		env := ComputedEnv{Env: "staging", Node: "vm1"}
		matcher := NewConditionMatcher(env)
		filtered := matcher.FilterHooks(hooks)

		assert.Len(t, filtered, 1)
		assert.Equal(t, "Always run", filtered[0].Name)
	})
}
