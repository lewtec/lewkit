package make

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// functionCall carries one built-in invocation's raw arguments and context.
type functionCall struct {
	rest  string
	auto  map[string]string
	depth int
}

func (c functionCall) expandAll(f *File) (string, error) {
	return f.expandDepth(c.rest, c.auto, c.depth+1)
}

func (c functionCall) args(f *File, arity int) ([]string, error) {
	parts := splitComma(c.rest)
	if arity > 0 && len(parts) > arity {
		tail := strings.Join(parts[arity-1:], ",")
		parts = append(append([]string{}, parts[:arity-1]...), tail)
	}
	for i := range parts {
		v, err := f.expandDepth(parts[i], c.auto, c.depth+1)
		if err != nil {
			return nil, err
		}
		parts[i] = v
	}
	return parts, nil
}

// builtin is one GNU make function object.
// Arity is the maximum number of comma-separated arguments. A negative arity
// means variadic; arity 1 receives the raw argument without splitting commas.
type builtin interface {
	Name() string
	Arity() int
	Call(f *File, call functionCall) (string, error)
}

var builtins = map[string]builtin{}

func init() {
	registerBuiltins(
		textFn{"wildcard", func(f *File, arg string) (string, error) { return f.fnWildcard(arg) }},
		textFn{"strip", valueText(func(arg string) string { return strings.Join(strings.Fields(arg), " ") })},
		textFn{"sort", valueText(sortWords)},
		textFn{"words", valueText(func(arg string) string { return strconv.Itoa(len(strings.Fields(arg))) })},
		textFn{"firstword", valueText(func(arg string) string {
			fields := strings.Fields(arg)
			if len(fields) == 0 {
				return ""
			}
			return fields[0]
		})},
		textFn{"lastword", valueText(func(arg string) string {
			fields := strings.Fields(arg)
			if len(fields) == 0 {
				return ""
			}
			return fields[len(fields)-1]
		})},
		textFn{"dir", valueText(func(arg string) string { return mapWords(arg, dirOf) })},
		textFn{"notdir", valueText(func(arg string) string { return mapWords(arg, notDir) })},
		textFn{"suffix", valueText(func(arg string) string { return mapWords(arg, suffixOf) })},
		textFn{"basename", valueText(func(arg string) string { return mapWords(arg, baseOf) })},
		textFn{"abspath", func(f *File, arg string) (string, error) { return mapWords(arg, f.absPath), nil }},
		textFn{"realpath", func(f *File, arg string) (string, error) { return f.fnRealpath(arg), nil }},

		argsFn{"subst", 3, func(parts []string) string {
			return strings.ReplaceAll(parts[2], parts[0], parts[1])
		}},
		argsFn{"patsubst", 3, func(parts []string) string {
			return patsubst(parts[0], parts[1], parts[2])
		}},
		argsFn{"findstring", 2, func(parts []string) string {
			if strings.Contains(parts[1], parts[0]) {
				return parts[0]
			}
			return ""
		}},
		argsFn{"filter", 2, func(parts []string) string { return filterWords(parts[0], parts[1], false) }},
		argsFn{"filter-out", 2, func(parts []string) string { return filterWords(parts[0], parts[1], true) }},
		argsFn{"word", 2, func(parts []string) string { return wordAt(parts[0], parts[1]) }},
		argsFn{"wordlist", 3, func(parts []string) string { return wordList(parts[0], parts[1], parts[2]) }},
		argsFn{"addprefix", 2, func(parts []string) string {
			return mapWords(parts[1], func(w string) string { return parts[0] + w })
		}},
		argsFn{"addsuffix", 2, func(parts []string) string {
			return mapWords(parts[1], func(w string) string { return w + parts[0] })
		}},
		argsFn{"join", 2, func(parts []string) string { return joinWords(parts[0], parts[1]) }},

		foreachFn{},
		ifFn{},
		orFn{},
		andFn{},
		callFn{},
		originFn{},
		valueFn{},
		errorFn{},
		logFn{name: "warning"},
		logFn{name: "info"},
		evalFn{},
		fileFn{},
		shellFn{},
	)
}

func registerBuiltins(list ...builtin) {
	for _, fn := range list {
		builtins[fn.Name()] = fn
	}
}

func lookupBuiltin(name string) (builtin, bool) {
	fn, ok := builtins[name]
	return fn, ok
}

// textFn is a one-argument function over the unsplit raw text.
type textFn struct {
	name string
	eval func(*File, string) (string, error)
}

func valueText(eval func(string) string) func(*File, string) (string, error) {
	return func(_ *File, arg string) (string, error) { return eval(arg), nil }
}

func (fn textFn) Name() string { return fn.name }
func (textFn) Arity() int      { return 1 }

func (fn textFn) Call(f *File, call functionCall) (string, error) {
	arg, err := call.expandAll(f)
	if err != nil {
		return "", err
	}
	return fn.eval(f, arg)
}

// argsFn is a fixed-arity function whose arguments expand individually.
type argsFn struct {
	name  string
	arity int
	eval  func([]string) string
}

func (fn argsFn) Name() string { return fn.name }
func (fn argsFn) Arity() int   { return fn.arity }

func (fn argsFn) Call(f *File, call functionCall) (string, error) {
	parts, err := call.args(f, fn.arity)
	if err != nil {
		return "", err
	}
	if len(parts) < fn.arity {
		return "", nil
	}
	return fn.eval(parts), nil
}

type foreachFn struct{}

func (foreachFn) Name() string { return "foreach" }
func (foreachFn) Arity() int   { return 3 }

func (foreachFn) Call(f *File, call functionCall) (string, error) {
	parts := splitComma(call.rest)
	if len(parts) < 3 {
		return "", nil
	}
	name, err := f.expandDepth(parts[0], call.auto, call.depth+1)
	if err != nil {
		return "", err
	}
	list, err := f.expandDepth(parts[1], call.auto, call.depth+1)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	first := true
	for _, word := range strings.Fields(list) {
		var part string
		err := f.withVar(strings.TrimSpace(name), word, func() error {
			var err error
			part, err = f.expandDepth(parts[2], call.auto, call.depth+1)
			return err
		})
		if err != nil {
			return "", err
		}
		if !first {
			b.WriteByte(' ')
		}
		first = false
		b.WriteString(part)
	}
	return b.String(), nil
}

type ifFn struct{}

func (ifFn) Name() string { return "if" }
func (ifFn) Arity() int   { return 3 }

func (ifFn) Call(f *File, call functionCall) (string, error) {
	parts := splitComma(call.rest)
	if len(parts) == 0 {
		return "", nil
	}
	cond, err := f.expandDepth(parts[0], call.auto, call.depth+1)
	if err != nil {
		return "", err
	}
	take := 1
	if strings.TrimSpace(cond) == "" {
		take = 2
	}
	if take >= len(parts) {
		return "", nil
	}
	return f.expandDepth(parts[take], call.auto, call.depth+1)
}

type orFn struct{}

func (orFn) Name() string { return "or" }
func (orFn) Arity() int   { return -1 }

func (orFn) Call(f *File, call functionCall) (string, error) {
	for _, part := range splitComma(call.rest) {
		v, err := f.expandDepth(part, call.auto, call.depth+1)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(v) != "" {
			return v, nil
		}
	}
	return "", nil
}

type andFn struct{}

func (andFn) Name() string { return "and" }
func (andFn) Arity() int   { return -1 }

func (andFn) Call(f *File, call functionCall) (string, error) {
	var last string
	for _, part := range splitComma(call.rest) {
		v, err := f.expandDepth(part, call.auto, call.depth+1)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(v) == "" {
			return "", nil
		}
		last = v
	}
	return last, nil
}

type callFn struct{}

func (callFn) Name() string { return "call" }
func (callFn) Arity() int   { return -1 }

func (callFn) Call(f *File, call functionCall) (string, error) {
	parts := splitComma(call.rest)
	if len(parts) == 0 {
		return "", nil
	}
	name, err := f.expandDepth(strings.TrimSpace(parts[0]), call.auto, call.depth+1)
	if err != nil {
		return "", err
	}
	args := make([]string, 0, len(parts)-1)
	for _, part := range parts[1:] {
		v, err := f.expandDepth(part, call.auto, call.depth+1)
		if err != nil {
			return "", err
		}
		args = append(args, v)
	}
	v, ok := f.vars[strings.TrimSpace(name)]
	if !ok {
		return "", nil
	}
	var out string
	err = f.withCall(strings.TrimSpace(name), args, func() error {
		if v.simple {
			out = v.value
			return nil
		}
		out, err = f.expandDepth(v.value, call.auto, call.depth+1)
		return err
	})
	return out, err
}

type originFn struct{}

func (originFn) Name() string { return "origin" }
func (originFn) Arity() int   { return 1 }

func (originFn) Call(f *File, call functionCall) (string, error) {
	arg, err := call.expandAll(f)
	if err != nil {
		return "", err
	}
	return f.fnOrigin(strings.TrimSpace(arg), call.auto), nil
}

type valueFn struct{}

func (valueFn) Name() string { return "value" }
func (valueFn) Arity() int   { return 1 }

func (valueFn) Call(f *File, call functionCall) (string, error) {
	arg, err := call.expandAll(f)
	if err != nil {
		return "", err
	}
	if v, ok := f.vars[strings.TrimSpace(arg)]; ok {
		return v.value, nil
	}
	return "", nil
}

type errorFn struct{}

func (errorFn) Name() string { return "error" }
func (errorFn) Arity() int   { return 1 }

func (errorFn) Call(f *File, call functionCall) (string, error) {
	arg, err := call.expandAll(f)
	if err != nil {
		return "", err
	}
	return "", fmt.Errorf("%w: %s", ErrFileCallFuncMake, strings.TrimSpace(arg))
}

type logFn struct {
	name string
}

func (fn logFn) Name() string { return fn.name }
func (logFn) Arity() int      { return 1 }

func (logFn) Call(f *File, call functionCall) (string, error) {
	_, err := call.expandAll(f)
	return "", err
}

type evalFn struct{}

func (evalFn) Name() string { return "eval" }
func (evalFn) Arity() int   { return 1 }

func (evalFn) Call(f *File, call functionCall) (string, error) {
	text, err := call.expandAll(f)
	if err != nil {
		return "", err
	}
	if err := f.parseSrc(f.ctx, f.path, text+"\n"); err != nil {
		return "", err
	}
	return "", nil
}

type shellFn struct{}

func (shellFn) Name() string { return "shell" }
func (shellFn) Arity() int   { return 1 }

func (shellFn) Call(f *File, call functionCall) (string, error) {
	arg, err := call.expandAll(f)
	if err != nil {
		return "", err
	}
	return f.shell(arg)
}

type fileFn struct{}

func (fileFn) Name() string { return "file" }
func (fileFn) Arity() int   { return 2 }

func (fileFn) Call(f *File, call functionCall) (string, error) {
	parts, err := call.args(f, 2)
	if err != nil {
		return "", err
	}
	if len(parts) == 0 {
		return "", nil
	}
	s := strings.TrimSpace(parts[0])
	text := ""
	if len(parts) > 1 {
		text = parts[1]
	}
	for _, op := range []string{">>", ">", "<"} {
		if !strings.HasPrefix(s, op) {
			continue
		}
		name := strings.TrimSpace(s[len(op):])
		path := name
		if !filepath.IsAbs(path) && f.dir != "" {
			path = filepath.Join(f.dir, path)
		}
		switch op {
		case "<":
			data, err := os.ReadFile(path)
			if err != nil {
				if os.IsNotExist(err) {
					return "", nil
				}
				return "", err
			}
			value := strings.TrimSuffix(string(data), "\n")
			return strings.TrimSuffix(value, "\r"), nil
		case ">":
			return "", os.WriteFile(path, []byte(text), 0o644)
		case ">>":
			file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
			if err != nil {
				return "", err
			}
			if _, err := file.WriteString(text); err != nil {
				_ = file.Close()
				return "", err
			}
			return "", file.Close()
		}
	}
	return "", nil
}
