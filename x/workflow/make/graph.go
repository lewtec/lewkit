package make

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/lewtec/lewkit/x/errs"
	lewpath "github.com/lewtec/lewkit/x/path"
	"github.com/lewtec/lewkit/x/workflow"
)

type resolved struct {
	prereqs []string
	order   []string
	recipe  []string
	stem    string
	outputs []string
	pattern *patternSpec
}

type patternKey struct {
	pattern *patternSpec
	stem    string
}

type builder struct {
	f        *File
	steps    map[string]*workflow.Step
	order    []string
	visiting map[string]bool
	done     map[string]bool
	alias    map[string]string
	groups   map[patternKey]string
}

// Graph resolves targets into a workflow graph. An empty list builds the
// default goal.
func (f *File) Graph(ctx context.Context, targets []string) (workflow.Graph, error) {
	f.ctx = ctx
	if len(targets) == 0 {
		var err error
		targets, err = f.defaultGoals()
		if err != nil {
			return workflow.Graph{}, err
		}
	}
	if len(targets) == 0 {
		return workflow.Graph{}, fmt.Errorf("make: %w", workflow.ErrNoTarget)
	}
	b := &builder{
		f:        f,
		steps:    map[string]*workflow.Step{},
		visiting: map[string]bool{},
		done:     map[string]bool{},
		alias:    map[string]string{},
		groups:   map[patternKey]string{},
	}
	for _, target := range targets {
		if err := b.need(target, nil); err != nil {
			return workflow.Graph{}, err
		}
	}
	g := workflow.Graph{Dir: f.dir, Defaults: append([]string{}, targets...), Alias: b.alias}
	for _, name := range b.order {
		g.Steps = append(g.Steps, *b.steps[name])
	}
	return g, nil
}

func (f *File) defaultGoals() ([]string, error) {
	if v, ok := f.vars[".DEFAULT_GOAL"]; ok && strings.TrimSpace(v.value) != "" {
		text := v.value
		var err error
		if !v.simple {
			text, err = f.expand(v.value, nil)
			if err != nil {
				return nil, err
			}
		}
		return strings.Fields(text), nil
	}
	if f.first == "" {
		return nil, nil
	}
	return []string{f.first}, nil
}

func (b *builder) need(target string, inherited []targetVar) error {
	if canon, ok := b.alias[target]; ok {
		target = canon
	}
	if b.done[target] {
		return nil
	}
	if b.visiting[target] {
		return fmt.Errorf("make: %w: %s", errs.ErrCycle, target)
	}
	b.visiting[target] = true
	spec := b.f.ruleFor(target)
	if spec == nil {
		if exists(b.f.dir, target) {
			b.visiting[target] = false
			b.done[target] = true
			return nil
		}
		return fmt.Errorf("make: %w: %s", ErrNoRule, target)
	}
	scope := append(append([]targetVar{}, inherited...), b.f.targetVarsFor(target)...)
	if spec.pattern != nil {
		key := patternKey{pattern: spec.pattern, stem: spec.stem}
		if canon, ok := b.groups[key]; ok {
			b.alias[target] = canon
			b.visiting[target] = false
			b.done[target] = true
			return nil
		}
		b.groups[key] = target
		for _, out := range spec.outputs {
			if out != target {
				b.alias[out] = target
			}
		}
	}
	for _, pre := range spec.prereqs {
		if err := b.need(pre, scope); err != nil {
			return err
		}
	}
	for _, pre := range spec.order {
		if err := b.need(pre, scope); err != nil {
			return err
		}
	}
	b.visiting[target] = false
	b.done[target] = true
	return b.emit(target, spec, scope)
}

func (f *File) ruleFor(target string) *resolved {
	var extraPre, extraOrd, recipe []string
	stem := ""
	if rule, ok := f.explicit[target]; ok {
		extraPre = rule.prereqs
		extraOrd = rule.order
		recipe = rule.recipe
		stem = rule.stem
	}
	if len(recipe) > 0 {
		return &resolved{prereqs: uniq(extraPre), order: uniq(extraOrd), recipe: recipe, stem: stem}
	}
	if pat := f.matchPattern(target); pat != nil {
		// The pattern's own prerequisites stay first, so $< is the source file.
		// Extra prerequisites named on the target come after them.
		pat.prereqs = uniq(append(append([]string{}, pat.prereqs...), extraPre...))
		pat.order = uniq(append(append([]string{}, pat.order...), extraOrd...))
		return pat
	}
	if _, ok := f.explicit[target]; ok {
		return &resolved{prereqs: uniq(extraPre), order: uniq(extraOrd), stem: stem}
	}
	if f.phonies[target] {
		return &resolved{}
	}
	return nil
}

func (f *File) matchPattern(target string) *resolved {
	stack := map[string]bool{target: true}
	for i := range f.patterns {
		pat := &f.patterns[i]
		if pat.body == nil {
			continue
		}
		stem, ok := pat.match(target)
		if !ok {
			continue
		}
		prereqs := applyStem(pat.body.prereqs, stem)
		good := f.prereqsMakeable(prereqs, stack, pat.targets[0] == "%")
		if !good {
			continue
		}
		outputs := make([]string, 0, len(pat.targets))
		for _, name := range pat.targets {
			outputs = append(outputs, strings.ReplaceAll(name, "%", stem))
		}
		return &resolved{
			prereqs: prereqs,
			order:   applyStem(pat.body.order, stem),
			recipe:  pat.body.recipe,
			stem:    stem,
			outputs: outputs,
			pattern: pat,
		}
	}
	return nil
}

func (p *patternSpec) match(target string) (string, bool) {
	for _, name := range p.targets {
		if stem, ok := stemOf(name, target); ok {
			return stem, true
		}
	}
	return "", false
}

func (f *File) canMake(target string, visiting map[string]bool) bool {
	if len(visiting) > 32 || visiting[target] {
		return false
	}
	if _, ok := f.explicit[target]; ok {
		return true
	}
	if f.phonies[target] {
		return true
	}
	if exists(f.dir, target) {
		return true
	}
	visiting[target] = true
	defer delete(visiting, target)
	for i := range f.patterns {
		pat := &f.patterns[i]
		if pat.body == nil {
			continue
		}
		stem, ok := pat.match(target)
		if !ok {
			continue
		}
		prereqs := applyStem(pat.body.prereqs, stem)
		if f.prereqsMakeable(prereqs, visiting, pat.targets[0] == "%") {
			return true
		}
	}
	return false
}

// prereqsMakeable reports whether a pattern rule can build its prerequisites.
// A match-anything pattern only accepts prerequisites that already exist or
// have an explicit rule, so `%: %.o` cannot chain through itself.
func (f *File) prereqsMakeable(prereqs []string, visiting map[string]bool, terminal bool) bool {
	if len(prereqs) == 0 {
		return false
	}
	for _, pre := range prereqs {
		if terminal {
			if _, ok := f.explicit[pre]; ok || exists(f.dir, pre) {
				continue
			}
			return false
		}
		if !f.canMake(pre, visiting) {
			return false
		}
	}
	return true
}

func (b *builder) emit(target string, spec *resolved, scope []targetVar) error {
	auto := automatic(b.f.dir, target, spec.stem, spec.prereqs)
	var deps []string
	for _, pre := range spec.prereqs {
		if canon, ok := b.alias[pre]; ok {
			pre = canon
		}
		if _, ok := b.steps[pre]; ok {
			deps = append(deps, pre)
		}
	}
	for _, pre := range spec.order {
		if canon, ok := b.alias[pre]; ok {
			pre = canon
		}
		if _, ok := b.steps[pre]; ok {
			deps = append(deps, pre)
		}
	}
	hasRecipe := len(spec.recipe) > 0
	phony := b.f.phonies[target]
	if !hasRecipe && !exists(b.f.dir, target) {
		phony = true
	}
	inputs := append([]string{}, spec.prereqs...)
	if !phony {
		inputs = append(inputs, b.f.rel(b.f.path))
	}
	var tasks []workflow.Task
	if hasRecipe {
		recipe := spec.recipe
		tasks = append(tasks, workflow.Thunk{Eval: func(context.Context) ([]workflow.Command, error) {
			return b.expandRecipe(target, recipe, auto, scope)
		}})
	}
	step := &workflow.Step{
		Name:   target,
		Deps:   uniq(deps),
		Inputs: uniq(inputs),
		Dir:    b.f.dir,
		Tasks:  tasks,
		Phony:  phony,
		Desc:   target,
	}
	if !phony {
		if len(spec.outputs) > 0 {
			step.Outputs = spec.outputs
		} else {
			step.Outputs = []string{target}
		}
	}
	b.steps[target] = step
	b.order = append(b.order, target)
	return nil
}

func (b *builder) expandRecipe(target string, recipe []string, auto map[string]string, scope []targetVar) ([]workflow.Command, error) {
	b.f.expandMu.Lock()
	defer b.f.expandMu.Unlock()
	var cmds []workflow.Command
	var env []string
	err := b.f.withTargetVarList(scope, func() error {
		var err error
		cmds, err = b.f.recipes(recipe, auto)
		if err != nil {
			return err
		}
		env, err = b.f.recipeEnv()
		return err
	})
	if err != nil {
		return nil, err
	}
	for i := range cmds {
		cmds[i].Dir = b.f.dir
		cmds[i].Env = env
	}
	return cmds, nil
}

func (f *File) recipes(lines []string, auto map[string]string) ([]workflow.Command, error) {
	if f.oneshell {
		var b strings.Builder
		ignore := false
		for i, raw := range lines {
			text, ign := recipeText(raw)
			if i == 0 {
				ignore = ign
			}
			expanded, err := f.expand(text, auto)
			if err != nil {
				return nil, err
			}
			var quiet bool
			expanded, quiet = recipeText(strings.TrimLeft(expanded, " \t"))
			if quiet {
				ignore = true
			}
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(expanded)
		}
		if b.Len() == 0 {
			return nil, nil
		}
		return []workflow.Command{{Text: b.String(), Ignore: ignore}}, nil
	}
	var out []workflow.Command
	for _, raw := range lines {
		text, ignore := recipeText(raw)
		expanded, err := f.expand(text, auto)
		if err != nil {
			return nil, err
		}
		// A macro can expand to several recipe lines. Split unescaped newlines
		// and strip prefixes on each line, keeping backslash continuations.
		for _, part := range splitRecipeText(expanded) {
			part, ign := recipeText(part)
			if ign {
				ignore = true
			}
			if strings.TrimSpace(part) == "" {
				continue
			}
			out = append(out, workflow.Command{Text: part, Ignore: ignore})
		}
	}
	return out, nil
}

func splitRecipeText(text string) []string {
	var out []string
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] != '\n' {
			continue
		}
		backslashes := 0
		for j := i - 1; j >= start && text[j] == '\\'; j-- {
			backslashes++
		}
		if backslashes%2 == 1 {
			continue
		}
		out = append(out, text[start:i])
		start = i + 1
	}
	out = append(out, text[start:])
	return out
}

func recipeText(line string) (string, bool) {
	i := 0
	for i < len(line) && strings.ContainsRune(" \t\r\n", rune(line[i])) {
		i++
	}
	ignore := false
	for i < len(line) {
		switch line[i] {
		case '@', '+':
			i++
		case '-':
			ignore = true
			i++
		default:
			return line[i:], ignore
		}
	}
	return "", ignore
}

func describe(cmds []workflow.Command, name string) string {
	for _, cmd := range cmds {
		if text := strings.TrimSpace(cmd.Text); text != "" {
			return text
		}
	}
	return name
}

func automatic(dir, target, stem string, prereqs []string) map[string]string {
	auto := map[string]string{
		"@": target,
		"^": strings.Join(uniq(prereqs), " "),
		"+": strings.Join(prereqs, " "),
		"*": stem,
	}
	if len(prereqs) > 0 {
		auto["<"] = prereqs[0]
	}
	var newer []string
	info, err := workflow.StatOutput(workflow.Join(dir, target))
	for _, pre := range prereqs {
		preInfo, preErr := os.Stat(workflow.Join(dir, pre))
		if preErr != nil || err != nil || preInfo.ModTime().After(info.ModTime()) {
			newer = append(newer, pre)
		}
	}
	auto["?"] = strings.Join(newer, " ")
	auto["@D"], auto["@F"] = splitDF(target)
	auto["<D"], auto["<F"] = splitDF(auto["<"])
	auto["*D"], auto["*F"] = splitDF(stem)
	auto["^D"] = mapWords(auto["^"], dirPart)
	auto["^F"] = mapWords(auto["^"], notDir)
	auto["+D"] = mapWords(auto["+"], dirPart)
	auto["+F"] = mapWords(auto["+"], notDir)
	auto["?D"] = mapWords(auto["?"], dirPart)
	auto["?F"] = mapWords(auto["?"], notDir)
	for key, value := range auto {
		if len(key) == 1 {
			if alias, ok := autoAlias(key[0]); ok {
				auto[alias] = value
			}
		}
	}
	return auto
}

func splitDF(name string) (string, string) {
	if name == "" {
		return ".", ""
	}
	return dirPart(name), notDir(name)
}

func (f *File) rel(full string) string {
	rel, err := filepath.Rel(f.dir, full)
	if err != nil {
		return full
	}
	return lewpath.New(filepath.ToSlash(rel)).String()
}

func (f *File) recipeEnv() ([]string, error) {
	names := map[string]struct{}{}
	if f.exportAll {
		for name := range f.vars {
			names[name] = struct{}{}
		}
	}
	for name := range f.exported {
		names[name] = struct{}{}
	}
	if len(names) == 0 {
		return nil, nil
	}
	overlay := make([]string, 0, len(names))
	for name := range names {
		if f.unexported[name] {
			continue
		}
		v, ok := f.vars[name]
		if !ok {
			continue
		}
		value := v.value
		if !v.simple {
			var err error
			value, err = f.expand(v.value, nil)
			if err != nil {
				return nil, err
			}
		}
		overlay = append(overlay, name+"="+value)
	}
	sort.Strings(overlay)
	if len(overlay) == 0 {
		return nil, nil
	}
	return mergeEnv(os.Environ(), overlay), nil
}

func mergeEnv(base, overlay []string) []string {
	out := append([]string(nil), base...)
	index := map[string]int{}
	for i, kv := range out {
		key, _, ok := strings.Cut(kv, "=")
		if ok {
			index[key] = i
		}
	}
	for _, kv := range overlay {
		key, _, ok := strings.Cut(kv, "=")
		if !ok || key == "" {
			continue
		}
		if i, found := index[key]; found {
			out[i] = kv
			continue
		}
		index[key] = len(out)
		out = append(out, kv)
	}
	return out
}
