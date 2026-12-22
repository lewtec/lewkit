package make

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/lewtec/lewkit/x/errs"
	"github.com/lewtec/lewkit/x/test"
	"github.com/lewtec/lewkit/x/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeFile(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, name)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
}

func TestExpandAndCondition(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.c", "")
	writeFile(t, dir, "b.c", "")
	writeFile(t, dir, "Makefile", `
MODE =
ifeq ($(MODE),)
MODE = release
else ifeq ($(MODE),debug)
MODE = debug
else
MODE = other
endif
SRCS = $(wildcard *.c)
OBJS = $(SRCS:.c=.o)
define note
mode=$(1)
endef
all:
	echo $(MODE) $(OBJS) $(call note,ok)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	require.NotEmpty(t, g.Steps)
	var got string
	for _, step := range g.Steps {
		if step.Name == "all" {
			got = commandText(t, step)
		}
	}
	assert.Contains(t, got, "release")
	assert.Contains(t, got, "a.o")
	assert.Contains(t, got, "b.o")
	assert.Contains(t, got, "mode=ok")
}

func TestCommandLineOverridesMakefile(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
CC = from-file
all:
	echo $(CC)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, []string{"CC=from-cli"}, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, g.Steps, 1)
	assert.Contains(t, commandText(t, g.Steps[0]), "from-cli")
}

func TestPathFunctions(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
all:
	echo $(dir src/foo.c)|$(notdir src/foo.c)|$(suffix src/foo.c)|$(basename src/foo.tar.gz)|$(abspath foo.c)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	got := commandText(t, g.Steps[0])
	assert.Contains(t, got, "src/|foo.c|.c|src/foo.tar|")
	assert.Contains(t, got, filepath.Join(dir, "foo.c"))
	d, base := splitDF("src/foo.c")
	assert.Equal(t, "src", d)
	assert.Equal(t, "foo.c", base)
	assert.Equal(t, "./", dirOf("foo.c"))
	assert.Equal(t, "a/b/", dirOf("a/b/"))
	assert.Equal(t, "", notDir("a/b/"))
	assert.Equal(t, "", suffixOf(".bashrc"))
}

func TestIfdefEmptyIsFalse(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
empty :=
ref = $(empty)
ifdef empty
got := bad
else
got := good
endif
ifdef ref
nest := yes
else
nest := no
endif
all:
	echo $(got):$(nest)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[0]), "good:yes")
}

func TestMissingIncludeRemade(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
include gen.mk
all:
	echo $(X)
gen.mk:
	echo X=1 > gen.mk
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[0]), "1")
}

func TestMissingIncludeNoRule(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
include missing.mk
all:
	echo hi
`)
	_, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.ErrorIs(t, err, ErrNoRule)
	assert.Contains(t, err.Error(), "missing.mk")
}

func TestMissingIncludeRecipeFails(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
include missing.mk
missing.mk: dep
	echo X=1 > missing.mk
dep:
	echo fail-dep >&2
	false
all:
	echo hi
`)
	_, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing.mk")
	assert.Contains(t, err.Error(), "dep")
}

func TestPatternPrereqStaysFirst(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "main.c", "int main(void){return 0;}\n")
	writeFile(t, dir, "main.h", "\n")
	writeFile(t, dir, "Makefile", `
main.o: main.h
%.o: %.c
	echo $<
all: main.o
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), []string{"main.o"})
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[len(g.Steps)-1]), "main.c")
}

func TestWildcardKeepsDotSlash(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "crt/a.c", "int a;\n")
	writeFile(t, dir, "Makefile", `
SRCS := $(wildcard ./crt/*.c)
OBJS := $(patsubst ./%,%.o,$(basename $(SRCS)))
all:
	echo $(OBJS)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[0]), "crt/a.o")
}

func TestEmptyTargetAssign(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
X :=
$(X): FOO = 1
all:
	echo ok
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[0]), "ok")
}

func TestEmptyIfElse(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
A :=
B := yes
all:
	echo $(if $(A),no,)
	echo $(if $(B),yes,)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	cmds := stepCommands(t, g.Steps[0])
	require.Len(t, cmds, 2)
	assert.Equal(t, "echo", strings.TrimSpace(cmds[0].Text))
	assert.Contains(t, cmds[1].Text, "yes")
}

func TestShellBalancedParens(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
try-run = $(shell if ($(1)); then echo $(2); else echo $(3); fi)
all:
	echo $(call try-run,true,yes,no)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[0]), "yes")
}

func TestOptionalIncludeMissing(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
-include missing.mk
all:
	echo hi
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[0]), "hi")
}

func TestTabbedAssignOutsideRule(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
ifeq (1,1)
	FOO := from-nested
endif
all:
	echo $(FOO)
	BAR=kept echo $$BAR
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	var got strings.Builder
	for _, cmd := range stepCommands(t, g.Steps[0]) {
		got.WriteString(cmd.Text)
		got.WriteByte('\n')
	}
	assert.Contains(t, got.String(), "from-nested")
	assert.Contains(t, got.String(), "BAR=kept")
}

func TestTabbedCommentOutsideRule(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
ifeq ($(X),y)
FOO := other
else
	# keep this assignment
	FOO := skipped
endif
all:
	echo $(FOO)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, []string{"all"})
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), []string{"all"})
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[0]), "skipped")
}

func TestQuietPrefixAfterExpand(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
Q = @
all:
	$(Q)echo hi
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Equal(t, "echo hi", commandText(t, g.Steps[0]))
	assert.Contains(t, f.vars["MAKE"].value, "workflow make")
	assert.Contains(t, f.vars["MAKEFLAGS"].value, "--no-print-directory")
}

func TestIfFilterCommaStaysNested(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
empty :=
hit := __all
no := $(if $(filter __%,$(empty)),bad,good)
yes := $(if $(filter __%,$(hit)),bad,good)
$(if $(filter __%,$(empty)), \
	$(error should-not-fire))
all:
	echo $(no):$(yes)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[0]), "good:bad")
}

func TestNestedFunctions(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
NODEPS := clean distclean
RESULT := $(words $(findstring foo,$(filter foo bar,foo bar baz)))
all:
	echo $(RESULT)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[0]), "1")
}

func TestEnvCCSurvivesConditionalAssign(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CC", "/opt/conda/bin/x86_64-conda-linux-gnu-gcc")
	writeFile(t, dir, "Makefile", `
CC ?= gcc
all:
	echo $(CC)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[0]), "x86_64-conda-linux-gnu-gcc")
}

func TestDepfileMergesHeader(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "main.c", "")
	writeFile(t, dir, "util.h", "")
	writeFile(t, dir, "main.d", "main.o: main.c util.h\n")
	writeFile(t, dir, "Makefile", `
-include main.d
main.o: main.c
	echo $^ > deps.txt
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), []string{"main.o"})
	require.NoError(t, err)
	require.Len(t, g.Steps, 1)
	assert.Contains(t, commandText(t, g.Steps[0]), "main.c")
	assert.Contains(t, commandText(t, g.Steps[0]), "util.h")
}

func TestCycle(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
a: b
	echo a
b: a
	echo b
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	_, err = f.Graph(t.Context(), []string{"a"})
	require.ErrorIs(t, err, errs.ErrCycle)
}

func expandTask(t *testing.T, task workflow.Task) []workflow.Command {
	t.Helper()
	switch v := task.(type) {
	case workflow.Command:
		return []workflow.Command{v}
	case workflow.Thunk:
		cmds, err := v.Eval(t.Context())
		require.NoError(t, err)
		return cmds
	default:
		require.FailNowf(t, "unexpected task", "%T", task)
		return nil
	}
}

func stepCommands(t *testing.T, step workflow.Step) []workflow.Command {
	t.Helper()
	var out []workflow.Command
	for _, task := range step.Tasks {
		out = append(out, expandTask(t, task)...)
	}
	return out
}

func commandText(t *testing.T, step workflow.Step) string {
	t.Helper()
	require.NotEmpty(t, step.Tasks)
	cmds := stepCommands(t, step)
	require.NotEmpty(t, cmds)
	var out []string
	for _, cmd := range cmds {
		out = append(out, cmd.Text)
	}
	return strings.Join(out, "\n")
}

func TestEmptyVPATHDoesNotSwallow(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
VPATH :=
ifeq ($(X),)
ok := yes
endif
all:
	echo $(ok) [$(VPATH)]
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	require.NotEmpty(t, g.Steps)
	got := commandText(t, g.Steps[0])
	assert.Contains(t, got, "yes")
	assert.Contains(t, got, "[]")
}

func TestComputedAssignName(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
CONFIG_FOO := y
obj-y :=
obj-$(CONFIG_FOO) += foo.o
obj-$(CONFIG_BAR) += bar.o
all:
	echo [$(obj-y)]
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[0]), "[foo.o]")
}

func TestEmptySubstRef(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
dirs := foo/ bar/ baz
board-dirs := $(sort $(notdir $(dirs:/=)))
all:
	echo [$(board-dirs)][$$(dirs:/=)]
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	got := commandText(t, g.Steps[0])
	assert.Contains(t, got, "[bar baz foo]")
	assert.Contains(t, got, "[$(dirs:/=)]")
}

func TestLiteralDollarPipeline(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
AR := ar
cmd = $$($(AR) t $@ | sed)
all:
	echo $(cmd)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[0]), "$(ar t all | sed)")
}

func TestTargetSpecificStaysOnTarget(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
all: FOO = only-all
all: BAR := plain
all:
	echo A:$(FOO):$(BAR)
other:
	echo B:$(FOO):$(BAR)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), []string{"all", "other"})
	require.NoError(t, err)
	var all, other string
	for _, step := range g.Steps {
		switch step.Name {
		case "all":
			all = commandText(t, step)
		case "other":
			other = commandText(t, step)
		}
	}
	assert.Contains(t, all, "A:only-all:plain")
	assert.Contains(t, other, "B::")
}

func TestParseArgs(t *testing.T) {
	assigns, targets := ParseArgs([]string{"CC=gcc", "all", "CFLAGS=-O2"})
	assert.Equal(t, []string{"CC=gcc", "CFLAGS=-O2"}, assigns)
	assert.Equal(t, []string{"all"}, targets)
	assert.True(t, strings.Contains(strings.Join(assigns, " "), "CC"))
}

func TestShellStopsWhenContextCancels(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", "X := $(shell sleep 30)\nall:\n\techo $(X)\n")
	ctx, cancel := context.WithCancel(t.Context())
	errCh := make(chan error, 1)
	go func() {
		_, err := Load(ctx, filepath.Join(dir, "Makefile"), dir, nil, nil)
		errCh <- err
	}()
	time.Sleep(150 * time.Millisecond)
	cancel()
	select {
	case err := <-errCh:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(3 * time.Second):
		require.FailNow(t, fmt.Sprint("$(shell) kept running after cancel"))
	}
}

func TestEvalDefinesRules(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
define rule
$(1):
	echo $(1) > $(1)
endef
$(foreach c, generated, $(eval $(call rule,$(c))))
all: generated
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	_, err = workflow.Run(t.Context(), g, nil)
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(dir, "generated"))
	require.NoError(t, err)
	assert.Equal(t, "generated\n", string(data))
}

func TestSubstWithCommaVariable(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
comma := ,
all:
	echo $(subst $(comma),_,a,b)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[0]), "a_b")
}

func TestMultilineAssignmentWithPipe(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
combo = \
	if true | cat; then \
		echo joined; \
	fi
all:
	echo $(combo)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[0]), "joined")
}

func TestIncludeResolvesFromWorkDir(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "inc.mk", "VALUE := from-root\n")
	writeFile(t, dir, "sub/Makefile", "include inc.mk\nall:\n\techo $(VALUE)\n")
	f, err := Load(t.Context(), filepath.Join(dir, "sub/Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[0]), "from-root")
}

func TestStaticPatternKeepsSourceFirst(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.c", "")
	writeFile(t, dir, "a.h", "")
	writeFile(t, dir, "Makefile", `
%.o: %.c FORCE
	echo $< > $@
a.o: a.h
FORCE:
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), []string{"a.o"})
	require.NoError(t, err)
	require.Len(t, g.Steps, 2)
	assert.Contains(t, commandText(t, g.Steps[1]), "echo a.c > a.o")
}

func TestMultiTargetPatternIsSingleStep(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "foo.y", "")
	writeFile(t, dir, "Makefile", `
all: foo.tab.c foo.tab.h
%.tab.c %.tab.h: %.y FORCE
	echo gen > $(basename $@).c; echo gen > $(basename $@).h
FORCE:
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	_, err = workflow.Run(t.Context(), g, nil)
	require.NoError(t, err)
	for _, name := range []string{"foo.tab.c", "foo.tab.h"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		require.NoError(t, err)
		assert.Equal(t, "gen\n", string(data))
	}
}

func TestRecipeReadsOrderOnlyOutput(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
all: | flags
	echo $(file < flags) > out
flags:
	echo hello > flags
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), []string{"all"})
	require.NoError(t, err)
	_, err = workflow.Run(t.Context(), g, []string{"all"})
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(dir, "out"))
	require.NoError(t, err)
	assert.Equal(t, "hello\n", string(data))
}

func TestPhonyPrerequisiteWithoutRuleMatchesPattern(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
%config: helper FORCE
	echo config
.PHONY: helper FORCE
FORCE:
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, []string{"MAKECMDGOALS=defconfig"}, []string{"defconfig"})
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), []string{"defconfig"})
	require.NoError(t, err)
	found := false
	for _, step := range g.Steps {
		if step.Name == "defconfig" {
			found = true
			assert.Contains(t, commandText(t, step), "echo config")
		}
	}
	assert.True(t, found)
}

func TestDefineNewlineValue(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
define newline


endef
all:
	echo $(subst $(newline),_,a$(newline)b)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[0]), "a_b")
}

func TestConditionalRecipeLines(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
FLAG := yes
all:
ifeq ($(FLAG),yes)
	echo active
else
	echo inactive
endif
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	text := commandText(t, g.Steps[0])
	assert.Contains(t, text, "echo active")
	assert.NotContains(t, text, "echo inactive")
}

func TestConditionalAfterInlineRecipe(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
KERNELRELEASE = $(file < missing)
$(sort a b): . ;
ifeq ($(origin KERNELRELEASE),file)
VAL := yes
else
VAL := no
endif
all:
	echo $(VAL)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), []string{"all"})
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[len(g.Steps)-1]), "yes")
}

func TestAtPrefixAfterMultilineExpansion(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
define body

	@echo hi
endef
all:
	$(call body)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	text := commandText(t, g.Steps[0])
	assert.Contains(t, text, "echo hi")
	assert.NotContains(t, strings.TrimSpace(text), "@echo")
}

func TestMacroExpandsToSeparateRecipeLines(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
define body
	@echo one
	@:
	@:
endef
all:
	$(call body)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	cmds := stepCommands(t, g.Steps[0])
	require.Len(t, cmds, 3)
	assert.Equal(t, "echo one", cmds[0].Text)
	assert.Equal(t, ":", cmds[1].Text)
	assert.Equal(t, ":", cmds[2].Text)
	_, err = workflow.Run(t.Context(), g, nil)
	require.NoError(t, err)
}

func TestEscapedHashInAssignment(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
TEXT = \#include <x>
all:
	echo "$(TEXT)" > out
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[0]), `"#include <x>"`)
	_, err = workflow.Run(t.Context(), g, nil)
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(dir, "out"))
	require.NoError(t, err)
	assert.Equal(t, "#include <x>\n", string(data))
}

func TestDefineKeepsEscapedHashForShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		test.Skip(t, "Git sh echo handles \\# differently")
	}
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
define body
	echo \#define FOO 1
endef
all:
	$(call body) > out
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	_, err = workflow.Run(t.Context(), g, nil)
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(dir, "out"))
	require.NoError(t, err)
	assert.Equal(t, "#define FOO 1\n", string(data))
}

func TestDefineContinuationCollapsesToSpace(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
define body
	echo one; \
	echo two
endef
all:
	{ $(call body); } > out
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.NotContains(t, commandText(t, g.Steps[0]), "\\\n")
	_, err = workflow.Run(t.Context(), g, nil)
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(dir, "out"))
	require.NoError(t, err)
	assert.Equal(t, "one\ntwo\n", string(data))
}

func TestDotSlashPatternMatches(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "bounds.c", "")
	writeFile(t, dir, "Makefile", `
obj := .
all: bounds.s
$(obj)/%.s: $(obj)/%.c FORCE
	echo $< > $@
FORCE:
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), []string{"all"})
	require.NoError(t, err)
	_, err = workflow.Run(t.Context(), g, []string{"all"})
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(dir, "bounds.s"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "bounds.c")
}

func TestDotSlashDefaultGoal(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
obj := .
$(obj)/: dep
	@:
dep:
	echo hi > dep
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Contains(t, g.Defaults, "./")
	_, err = workflow.Run(t.Context(), g, nil)
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(dir, "dep"))
	require.NoError(t, err)
}

func TestAutomaticSubstReference(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.c", "")
	writeFile(t, dir, "Makefile", `
all: a.c
	echo $(<:%.c=%.o)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	assert.Contains(t, commandText(t, g.Steps[0]), "echo a.o")
}

func TestAutomaticDirFileModifiersPerWord(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "sub/a.lds", "")
	writeFile(t, dir, "sub/b.c", "")
	writeFile(t, dir, "Makefile", `
all: sub/a.lds sub/b.c
	echo $(^F) / $(^D)
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	text := commandText(t, g.Steps[0])
	assert.Contains(t, text, "a.lds b.c")
	assert.Contains(t, text, "sub sub")
}

func TestTargetSpecificVarsInheritToPrereqs(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
all: parent
parent: child
	@:
child:
	echo $(FLAG) > out
parent: FLAG := inherited
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), nil)
	require.NoError(t, err)
	_, err = workflow.Run(t.Context(), g, nil)
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(dir, "out"))
	require.NoError(t, err)
	assert.Equal(t, "inherited\n", string(data))
}

func TestConditionalAtEOFWithoutNewline(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", "ifneq ($(X),)\nVAL := a\nendif")
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	require.Nil(t, f.vars["VAL"])
}

func TestDotSlashTargetsNormalize(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", `
all: ./foo
./foo:
	echo hi > foo
`)
	f, err := Load(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, nil)
	require.NoError(t, err)
	g, err := f.Graph(t.Context(), []string{"all"})
	require.NoError(t, err)
	_, err = workflow.Run(t.Context(), g, []string{"all"})
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(dir, "foo"))
	require.NoError(t, err)
	assert.Equal(t, "hi\n", string(data))
}
