package driver

import (
	"context"
	"testing"

	"github.com/lewtec/lewkit/x/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw      string
		provider string
		arg      string
		shell    string
	}{
		{"mise:install", "mise", "install", ""},
		{"mise:install:go", "mise", "install:go", ""},
		{"make", "make", "", ""},
		{"make:all", "make", "all", ""},
		{"modot:format", "modot", "format", ""},
		{"x:ls -lha", "x", "ls -lha", ""},
		{"x.sh:ls -lha", "x", "ls -lha", "sh"},
		{"x.pwsh:Get-ChildItem", "x", "Get-ChildItem", "pwsh"},
		{"x./usr/bin/bash:ls -lha", "x", "ls -lha", "/usr/bin/bash"},
		{"x:echo a:b", "x", "echo a:b", ""},
	}
	for _, tc := range cases {
		got, err := Parse(tc.raw)
		require.NoError(t, err, tc.raw)
		assert.Equal(t, tc.provider, got.Provider, tc.raw)
		assert.Equal(t, tc.arg, got.Arg, tc.raw)
		assert.Equal(t, tc.shell, got.Shell, tc.raw)
	}

	for _, raw := range []string{"", " ", ":x", "x.:a", ".linux:a", "mise.bash:install"} {
		_, err := Parse(raw)
		require.Error(t, err, raw)
	}
}

func TestStepString(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "make:all", (Step{Provider: "make", Arg: "all"}).String())
	assert.Equal(t, "x.sh:ls -lha", (Step{Provider: "x", Arg: "ls -lha", Shell: "sh"}).String())
	assert.Equal(t, "x:echo hello", (Step{Provider: "x", Argv: []string{"echo", "hello"}}).String())
}

func TestFromValue(t *testing.T) {
	t.Parallel()

	step, err := FromValue("mise:codegen")
	require.NoError(t, err)
	assert.Equal(t, "mise", step.Provider)
	assert.Equal(t, "codegen", step.Arg)

	step, err = FromValue([]any{"echo", "hello world"})
	require.NoError(t, err)
	assert.Equal(t, "x", step.Provider)
	assert.Equal(t, []string{"echo", "hello world"}, step.Argv)

	step, err = FromValue([]string{"ls", "-lha"})
	require.NoError(t, err)
	assert.Equal(t, []string{"ls", "-lha"}, step.Argv)

	for _, bad := range []any{42, []any{}, []any{"echo", 1}, []string{}} {
		_, err = FromValue(bad)
		require.Error(t, err)
	}
}

type fakeProvider struct {
	steps []Step
}

func (p *fakeProvider) Name() string { return "fake" }

func (p *fakeProvider) Build(_ context.Context, req Request) (Plan, error) {
	p.steps = append(p.steps, req.Step)
	return Plan{
		Graph: workflow.Graph{
			Dir:   req.Root,
			Steps: []workflow.Step{{Name: "fake", Dir: req.Root, Phony: true}},
		},
		Targets: []string{"fake"},
	}, nil
}

func TestRunnerDispatchesToProvider(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	provider := &fakeProvider{}
	runner := &Runner{
		root:      root,
		providers: map[string]Provider{"fake": provider},
	}
	require.NoError(t, runner.Run(t.Context(), "fake:arg"))
	assert.Equal(t, []Step{{Provider: "fake", Arg: "arg"}}, provider.steps)

	err := runner.Run(t.Context(), "nope:a")
	require.ErrorIs(t, err, ErrUnknownProvider)
	assert.Contains(t, err.Error(), `unknown rule provider "nope"`)
}
