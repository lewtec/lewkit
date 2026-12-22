package container

import "strings"

// runValueFlags are the run flags that take a value, by short and long
// name.
var runValueFlags = map[string]bool{
	"e": true, "env": true,
	"v": true, "volume": true,
	"w": true, "workdir": true,
	"p": true, "publish": true,
	"name": true, "entrypoint": true, "memory": true, "cpus": true,
}

// execValueFlags are the exec flags that take a value. None of them do.
var execValueFlags = map[string]bool{}

// NormalizeArgs puts "--" after the image of run and after the container
// of exec, so that the x/cmd parser stops reading flags there and the
// container gets its own arguments. It leaves args alone when they already
// have a "--".
func NormalizeArgs(args []string) []string {
	start := 0
	if len(args) > 0 && args[0] == "container" {
		start = 1
	}
	if start >= len(args) {
		return args
	}
	var valueFlags map[string]bool
	switch args[start] {
	case "run":
		valueFlags = runValueFlags
	case "exec":
		valueFlags = execValueFlags
	default:
		return args
	}
	for _, arg := range args[start+1:] {
		if arg == "--" {
			return args
		}
	}
	for i := start + 1; i < len(args); i++ {
		arg := args[i]
		switch {
		case strings.HasPrefix(arg, "--"):
			name, _, hasValue := strings.Cut(arg[2:], "=")
			if !hasValue && valueFlags[name] {
				i++
			}
		case strings.HasPrefix(arg, "-") && len(arg) > 1:
			cluster := arg[1:]
			for j := 0; j < len(cluster); j++ {
				if !valueFlags[string(cluster[j])] {
					continue
				}
				if j == len(cluster)-1 {
					i++
				}
				break
			}
		default:
			out := make([]string, 0, len(args)+1)
			out = append(out, args[:i+1]...)
			out = append(out, "--")
			out = append(out, args[i+1:]...)
			return out
		}
	}
	return args
}
