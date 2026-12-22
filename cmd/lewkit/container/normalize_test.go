package container

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNormalizeArgs(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{
			name: "run image",
			in:   []string{"container", "run", "alpine"},
			want: []string{"container", "run", "alpine", "--"},
		},
		{
			name: "run flags before image",
			in:   []string{"container", "run", "-it", "--name", "web", "alpine", "sh"},
			want: []string{"container", "run", "-it", "--name", "web", "alpine", "--", "sh"},
		},
		{
			name: "run value flag",
			in:   []string{"container", "run", "-e", "A=1", "alpine", "-x"},
			want: []string{"container", "run", "-e", "A=1", "alpine", "--", "-x"},
		},
		{
			name: "run attached value",
			in:   []string{"container", "run", "-eA=1", "alpine"},
			want: []string{"container", "run", "-eA=1", "alpine", "--"},
		},
		{
			name: "run long value",
			in:   []string{"container", "run", "--volume=/tmp:/data", "alpine"},
			want: []string{"container", "run", "--volume=/tmp:/data", "alpine", "--"},
		},
		{
			name: "run already separated",
			in:   []string{"container", "run", "alpine", "--", "-x"},
			want: []string{"container", "run", "alpine", "--", "-x"},
		},
		{
			name: "exec",
			in:   []string{"container", "exec", "-it", "web", "sh"},
			want: []string{"container", "exec", "-it", "web", "--", "sh"},
		},
		{
			name: "other command",
			in:   []string{"container", "ps", "-a"},
			want: []string{"container", "ps", "-a"},
		},
		{
			name: "no subcommand",
			in:   []string{"container"},
			want: []string{"container"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require.Equal(t, test.want, NormalizeArgs(test.in))
		})
	}
}
