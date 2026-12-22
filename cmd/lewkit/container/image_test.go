package container

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"

	"github.com/lewtec/lewkit/x/errs"
	"github.com/stretchr/testify/require"
)

func TestParseReference(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"alpine", "docker.io/library/alpine:latest"},
		{"alpine:3.20", "docker.io/library/alpine:3.20"},
		{"library/alpine", "docker.io/library/alpine:latest"},
		{"ghcr.io/team/app:v1", "ghcr.io/team/app:v1"},
		{"localhost:5000/app", "localhost:5000/app:latest"},
		{"index.docker.io/library/alpine", "docker.io/library/alpine:latest"},
		{"alpine@sha256:abcd", "docker.io/library/alpine@sha256:abcd"},
	}
	for _, test := range tests {
		reference, err := ParseReference(test.in)
		require.NoError(t, err, test.in)
		require.Equal(t, test.want, reference.String(), test.in)
	}
	for _, bad := range []string{"", "alpine:", "alpine@", "/app", "ghcr.io//app"} {
		_, err := ParseReference(bad)
		require.ErrorIs(t, err, ErrInvalidReference, bad)
	}
}

func TestParseChallenge(t *testing.T) {
	scheme, params := parseChallenge(`Bearer realm="https://auth.example/token",service="registry.example",scope="repository:library/alpine:pull"`)
	require.Equal(t, "Bearer", scheme)
	require.Equal(t, "https://auth.example/token", params["realm"])
	require.Equal(t, "registry.example", params["service"])
	require.Equal(t, "repository:library/alpine:pull", params["scope"])
}

// tarEntry is one entry of a test layer.
type tarEntry struct {
	header tar.Header
	body   string
}

// tarLayer builds a tar stream of entries.
func tarLayer(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, entry := range entries {
		header := entry.header
		header.Size = int64(len(entry.body))
		require.NoError(t, w.WriteHeader(&header))
		if entry.body != "" {
			_, err := w.Write([]byte(entry.body))
			require.NoError(t, err)
		}
	}
	require.NoError(t, w.Close())
	return buf.Bytes()
}

func TestUnpackLayer(t *testing.T) {
	root := t.TempDir()
	first := tarLayer(t, []tarEntry{
		{header: tar.Header{Name: "etc/", Typeflag: tar.TypeDir, Mode: 0o755}},
		{header: tar.Header{Name: "etc/passwd", Typeflag: tar.TypeReg, Mode: 0o644}, body: "root"},
		{header: tar.Header{Name: "etc/link", Typeflag: tar.TypeSymlink, Linkname: "passwd"}},
		{header: tar.Header{Name: "etc/hard", Typeflag: tar.TypeLink, Linkname: "etc/passwd"}},
		{header: tar.Header{Name: "gone", Typeflag: tar.TypeReg, Mode: 0o644}, body: "old"},
		{header: tar.Header{Name: "var/old", Typeflag: tar.TypeReg, Mode: 0o644}, body: "old"},
	})
	require.NoError(t, unpackLayer(root, bytes.NewReader(first), ""))
	body, err := os.ReadFile(filepath.Join(root, "etc/passwd"))
	require.NoError(t, err)
	require.Equal(t, "root", string(body))
	body, err = os.ReadFile(filepath.Join(root, "etc/hard"))
	require.NoError(t, err)
	require.Equal(t, "root", string(body))
	link, err := os.Readlink(filepath.Join(root, "etc/link"))
	require.NoError(t, err)
	require.Equal(t, "passwd", link)
	second := tarLayer(t, []tarEntry{
		{header: tar.Header{Name: "gone", Typeflag: tar.TypeReg, Mode: 0o644}, body: "new"},
		{header: tar.Header{Name: ".wh.gone"}},
		{header: tar.Header{Name: "var/.wh..wh..opq"}},
		{header: tar.Header{Name: "var/new", Typeflag: tar.TypeReg, Mode: 0o644}, body: "new"},
	})
	require.NoError(t, unpackLayer(root, bytes.NewReader(second), ""))
	_, err = os.Stat(filepath.Join(root, "gone"))
	require.True(t, os.IsNotExist(err))
	_, err = os.Stat(filepath.Join(root, "var/old"))
	require.True(t, os.IsNotExist(err))
	_, err = os.Stat(filepath.Join(root, "var/new"))
	require.NoError(t, err)
}

func TestUnpackLayerGzip(t *testing.T) {
	layer := tarLayer(t, []tarEntry{
		{header: tar.Header{Name: "hello", Typeflag: tar.TypeReg, Mode: 0o644}, body: "world"},
	})
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	_, err := gz.Write(layer)
	require.NoError(t, err)
	require.NoError(t, gz.Close())
	root := t.TempDir()
	require.NoError(t, unpackLayer(root, bytes.NewReader(buf.Bytes()), "application/vnd.oci.image.layer.v1.tar+gzip"))
	body, err := os.ReadFile(filepath.Join(root, "hello"))
	require.NoError(t, err)
	require.Equal(t, "world", string(body))
}

func TestUnpackLayerUnsupported(t *testing.T) {
	_, _, err := decompress(bytes.NewReader(nil), "application/vnd.oci.image.layer.v1.tar+zstd")
	require.ErrorIs(t, err, errs.ErrUnsupported)
}

func TestUnpackLayerEscape(t *testing.T) {
	layer := tarLayer(t, []tarEntry{
		{header: tar.Header{Name: "../evil", Typeflag: tar.TypeReg, Mode: 0o644}, body: "x"},
	})
	err := unpackLayer(t.TempDir(), bytes.NewReader(layer), "")
	require.ErrorIs(t, err, ErrLayer)
}

func TestLayerPath(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "etc"), 0o755))
	require.NoError(t, os.Symlink("/etc", filepath.Join(root, "etc/link")))
	require.NoError(t, os.Symlink("../..", filepath.Join(root, "etc/up")))
	target, err := layerPath(root, "etc/link/passwd")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(root, "etc/passwd"), target)
	_, err = layerPath(root, "etc/up/outside")
	require.ErrorIs(t, err, ErrLayer)
}
