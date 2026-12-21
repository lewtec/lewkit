package pkg

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	_ "github.com/lewtec/lewkit/x/driver/fetchurl/native"
	_ "github.com/lewtec/lewkit/x/driver/httpclient/native"
	"github.com/lewtec/lewkit/x/errs"
	"github.com/lewtec/lewkit/x/tool"
	"github.com/lewtec/lewkit/x/tool/registry"
	"github.com/lewtec/lewkit/x/tool/registry/internal/install"

	"github.com/stretchr/testify/require"
)

const (
	sampleAntigravityVersion = "1.6.1"
	sampleAntigravitySHA512  = "30b9f46b8d3574f6b264ea4599d98ef026e32b46e0bcb1605221d8e2796968adf7ab5e5fafefde73719bca5fc3cc481fdc2716061d0463c76961533e3ebcf2c0"
	sampleAntigravityURL     = "https://storage.googleapis.com/antigravity-public/antigravity-cli/1.6.1-5833254750781440/linux-x64/cli_linux_x64.tar.gz"
)

func TestAntigravityCLIRegistered(t *testing.T) {
	t.Parallel()

	installed, err := registry.NewTool("antigravity-cli")
	require.NoError(t, err)

	checker, ok := installed.(tool.Checker)
	require.True(t, ok)
	checks := checker.InstallChecks()
	require.Len(t, checks, 1)
	require.Equal(t, "binary:agy", checks[0].Name())

	_, isArtifactTool := installed.(tool.ArtifactTool)
	require.True(t, isArtifactTool)
	_, isBinaryTool := installed.(tool.BinaryTool)
	require.True(t, isBinaryTool)
	_, isFixer := installed.(tool.Fixer)
	require.True(t, isFixer)
	_, isPinner := installed.(tool.Pinner)
	require.True(t, isPinner)
}

func TestAntigravityPlatform(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		goos, goarch string
		musl         bool
		want         string
	}{
		{"linux", "amd64", false, "linux_amd64"},
		{"linux", "arm64", false, "linux_arm64"},
		{"linux", "amd64", true, "linux_amd64_musl"},
		{"linux", "arm64", true, "linux_arm64_musl"},
		{"darwin", "amd64", false, "darwin_amd64"},
		{"darwin", "arm64", false, "darwin_arm64"},
		{"android", "arm64", false, "android_arm64"},
		{"windows", "amd64", false, "windows_amd64"},
		{"windows", "arm64", false, "windows_arm64"},
	} {
		t.Run(fmt.Sprintf("%s/%s/musl=%t", tc.goos, tc.goarch, tc.musl), func(t *testing.T) {
			t.Parallel()

			got, err := antigravityPlatform(tc.goos, tc.goarch, tc.musl)
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}

	for _, tc := range []struct {
		goos, goarch string
	}{
		{"plan9", "amd64"},
		{"freebsd", "amd64"},
		{"linux", "386"},
		{"windows", "386"},
	} {
		t.Run("unsupported/"+tc.goos+"/"+tc.goarch, func(t *testing.T) {
			t.Parallel()

			_, err := antigravityPlatform(tc.goos, tc.goarch, false)
			require.ErrorIs(t, err, install.ErrNoPlatformArtifact)
			require.ErrorIs(t, err, errs.ErrNotFound)
		})
	}
}

func TestAntigravityParseManifest(t *testing.T) {
	t.Parallel()

	manifest, err := parseAntigravityManifest([]byte(`
		{
			"version": " 1.6.1 ",
			"url": " https://example.com/agy.tar.gz ",
			"sha512": " abc123 "
		}
	`))
	require.NoError(t, err)
	require.Equal(t, antigravityManifest{
		Version: "1.6.1",
		URL:     "https://example.com/agy.tar.gz",
		SHA512:  "abc123",
	}, manifest)

	_, err = parseAntigravityManifest([]byte(`{"url":"https://example.com/agy","sha512":"abc"}`))
	require.ErrorIs(t, err, ErrEmptyAntigravityManifestVersion)
	require.ErrorIs(t, err, errs.ErrEmpty)

	_, err = parseAntigravityManifest([]byte(`{"version":"1.6.1","sha512":"abc"}`))
	require.ErrorIs(t, err, ErrMissingAntigravityManifestURL)
	require.ErrorIs(t, err, errs.ErrRequired)

	_, err = parseAntigravityManifest([]byte(`{"version":"1.6.1","url":"https://example.com/agy"}`))
	require.ErrorIs(t, err, ErrMissingAntigravityManifestSHA512)
	require.ErrorIs(t, err, errs.ErrRequired)

	_, err = parseAntigravityManifest([]byte(`not json`))
	require.Error(t, err)
}

func TestAntigravityListArtifactsByPlatform(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		goos, goarch string
		musl         bool
		wantPlatform string
	}{
		{"linux", "amd64", false, "linux_amd64"},
		{"linux", "arm64", false, "linux_arm64"},
		{"linux", "amd64", true, "linux_amd64_musl"},
		{"linux", "arm64", true, "linux_arm64_musl"},
		{"darwin", "amd64", false, "darwin_amd64"},
		{"darwin", "arm64", false, "darwin_arm64"},
		{"android", "arm64", false, "android_arm64"},
		{"windows", "amd64", false, "windows_amd64"},
		{"windows", "arm64", false, "windows_arm64"},
	} {
		t.Run(tc.wantPlatform, func(t *testing.T) {
			t.Parallel()

			installed := &antigravityCLITool{
				baseURL: "https://updates.example",
				goos:    tc.goos,
				goarch:  tc.goarch,
				isMusl:  func() bool { return tc.musl },
				fetchURL: func(_ context.Context, rawURL string) ([]byte, error) {
					require.Equal(t, "https://updates.example/manifests/"+tc.wantPlatform+".json", rawURL)
					return sampleAntigravityManifest(), nil
				},
			}

			versions, err := installed.ListVersions(t.Context())
			require.NoError(t, err)
			require.Equal(t, []string{sampleAntigravityVersion}, versions)

			artifacts, err := installed.ListArtifacts(t.Context(), "v"+sampleAntigravityVersion)
			require.NoError(t, err)
			require.Len(t, artifacts, 1)
			require.Equal(t, tc.goos, artifacts[0].OS)
			require.Equal(t, tc.goarch, artifacts[0].Arch)
			require.Equal(t, sampleAntigravityURL, artifacts[0].URL)
			require.Equal(t, "sha512:"+sampleAntigravitySHA512, artifacts[0].Hash)
		})
	}
}

func TestAntigravityListArtifactsRejectsOtherVersion(t *testing.T) {
	t.Parallel()

	installed := &antigravityCLITool{
		goos:   "linux",
		goarch: "amd64",
		isMusl: func() bool { return false },
		fetchURL: func(context.Context, string) ([]byte, error) {
			return sampleAntigravityManifest(), nil
		},
	}

	_, err := installed.ListArtifacts(t.Context(), "1.5.0")
	require.ErrorIs(t, err, ErrAntigravityVersionNotFound)
	require.ErrorIs(t, err, errs.ErrNotFound)
}

func TestAntigravityInstallTarGzExposesAgy(t *testing.T) {
	t.Parallel()

	const payload = `#!/bin/sh
echo antigravity
`
	archive := buildAntigravityTarGz(t, map[string]string{"antigravity": payload})
	sum := antigravitySHA512(archive)

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/manifests/linux_amd64.json":
			_, _ = writer.Write(antigravityManifestBody(sampleAntigravityVersion, "http://"+request.Host+"/cli_linux_x64.tar.gz", sum))
		case "/cli_linux_x64.tar.gz":
			_, _ = writer.Write(archive)
		default:
			http.NotFound(writer, request)
		}
	}))
	t.Cleanup(server.Close)

	installed := &antigravityCLITool{
		baseURL: server.URL,
		goos:    "linux",
		goarch:  "amd64",
		isMusl:  func() bool { return false },
	}
	destination := t.TempDir()
	require.NoError(t, installed.Install(t.Context(), "latest", destination))

	body, err := os.ReadFile(filepath.Join(destination, "agy"))
	require.NoError(t, err)
	require.Equal(t, payload, string(body))

	_, err = os.Stat(filepath.Join(destination, "antigravity"))
	require.ErrorIs(t, err, os.ErrNotExist)

	require.NoError(t, tool.RunChecks(t.Context(), destination, installed))
	require.NoError(t, installed.Fix(t.Context(), destination))
}

func TestAntigravityInstallRawExeExposesAgy(t *testing.T) {
	t.Parallel()

	payload := []byte("MZ fake windows binary")
	sum := antigravitySHA512(payload)

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/manifests/windows_amd64.json":
			_, _ = writer.Write(antigravityManifestBody(sampleAntigravityVersion, "http://"+request.Host+"/cli_windows_x64.exe", sum))
		case "/cli_windows_x64.exe":
			_, _ = writer.Write(payload)
		default:
			http.NotFound(writer, request)
		}
	}))
	t.Cleanup(server.Close)

	installed := &antigravityCLITool{
		baseURL: server.URL,
		goos:    "windows",
		goarch:  "amd64",
	}
	destination := t.TempDir()
	require.NoError(t, installed.Install(t.Context(), "latest", destination))

	body, err := os.ReadFile(filepath.Join(destination, "agy.exe"))
	require.NoError(t, err)
	require.Equal(t, payload, body)

	_, err = os.Stat(filepath.Join(destination, "cli.exe"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestAntigravityFixWithoutPayload(t *testing.T) {
	t.Parallel()

	installed := &antigravityCLITool{goos: "linux", goarch: "amd64"}
	err := installed.Fix(t.Context(), t.TempDir())
	require.ErrorIs(t, err, ErrAntigravityBinaryNotFound)
	require.ErrorIs(t, err, errs.ErrNotFound)
}

func sampleAntigravityManifest() []byte {
	return antigravityManifestBody(sampleAntigravityVersion, sampleAntigravityURL, sampleAntigravitySHA512)
}

func antigravityManifestBody(version, rawURL, sum string) []byte {
	return fmt.Appendf(nil, `{"version":%q,"url":%q,"sha512":%q}`, version, rawURL, sum)
}

func antigravitySHA512(body []byte) string {
	sum := sha512.Sum512(body)
	return hex.EncodeToString(sum[:])
}

func buildAntigravityTarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()

	var buffer bytes.Buffer
	gzipWriter := gzip.NewWriter(&buffer)
	tarWriter := tar.NewWriter(gzipWriter)

	for name, content := range files {
		header := &tar.Header{
			Name: name,
			Mode: 0o755,
			Size: int64(len(content)),
		}
		require.NoError(t, tarWriter.WriteHeader(header))
		_, err := tarWriter.Write([]byte(content))
		require.NoError(t, err)
	}

	require.NoError(t, tarWriter.Close())
	require.NoError(t, gzipWriter.Close())
	return buffer.Bytes()
}
