package pkg

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/lewtec/lewkit/x/errs"
	lewpath "github.com/lewtec/lewkit/x/path"
	"github.com/lewtec/lewkit/x/tool"
	"github.com/lewtec/lewkit/x/tool/registry/internal/install"
)

const antigravityManifestBaseURL = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app"

var (
	// ErrEmptyAntigravityManifestVersion is returned when the manifest has no version.
	ErrEmptyAntigravityManifestVersion = errs.Wrap(errs.ErrEmpty, "empty antigravity-cli manifest version")
	// ErrMissingAntigravityManifestURL is returned when the manifest has no download URL.
	ErrMissingAntigravityManifestURL = errs.Wrap(errs.ErrRequired, "antigravity-cli manifest missing url")
	// ErrMissingAntigravityManifestSHA512 is returned when the manifest has no SHA-512 digest.
	ErrMissingAntigravityManifestSHA512 = errs.Wrap(errs.ErrRequired, "antigravity-cli manifest missing sha512")
	// ErrAntigravityVersionNotFound is returned when the manifest only offers another version.
	ErrAntigravityVersionNotFound = errs.Wrap(errs.ErrNotFound, "antigravity-cli version not found")
	// ErrAntigravityBinaryNotFound is returned when an install tree has no antigravity payload.
	ErrAntigravityBinaryNotFound = errs.Wrap(errs.ErrNotFound, "antigravity-cli binary not found")
)

// antigravityManifest is one platform manifest from the official updater.
type antigravityManifest struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA512  string `json:"sha512"`
}

type antigravityCLITool struct {
	baseURL  string
	goos     string
	goarch   string
	isMusl   func() bool
	fetchURL func(context.Context, string) ([]byte, error)
}

func newAntigravityCLI() (tool.Tool, error) {
	return &antigravityCLITool{}, nil
}

func (t *antigravityCLITool) ListVersions(ctx context.Context) ([]string, error) {
	manifest, err := t.manifest(ctx)
	if err != nil {
		return nil, err
	}
	return []string{manifest.Version}, nil
}

func (t *antigravityCLITool) Install(ctx context.Context, version, destDir string) error {
	return install.InstallFirstArtifact(ctx, version, destDir, normalizeAntigravityVersion, t.ListVersions, t.ListArtifacts, t.InstallArtifact)
}

func (t *antigravityCLITool) Pin() tool.Pin {
	return tool.SemverPin()
}

func (t *antigravityCLITool) ListArtifacts(ctx context.Context, version string) ([]tool.Artifact, error) {
	manifest, err := t.manifest(ctx)
	if err != nil {
		return nil, err
	}
	requested := normalizeAntigravityVersion(version)
	if requested != "" && requested != "latest" && requested != normalizeAntigravityVersion(manifest.Version) {
		return nil, fmt.Errorf("%w: %s (latest is %s)", ErrAntigravityVersionNotFound, requested, manifest.Version)
	}
	goos, goarch := install.Host(t.goos, t.goarch)
	return []tool.Artifact{{
		OS:   goos,
		Arch: goarch,
		URL:  manifest.URL,
		Hash: tool.FormatHash("sha512", manifest.SHA512),
	}}, nil
}

func (t *antigravityCLITool) InstallArtifact(ctx context.Context, artifact tool.Artifact, destDir string) error {
	goos, _ := install.Host(t.goos, t.goarch)
	binary := antigravityBinaryName(goos)
	if !isAntigravityTarGz(artifact.URL) {
		return tool.DownloadFile(ctx, artifact.URL, filepath.Join(destDir, binary), tool.DownloadOptions{
			Hash: artifact.Hash,
			Size: artifact.Size,
			Mode: 0o755,
		})
	}
	if err := tool.InstallArtifact(ctx, artifact, destDir, tool.DownloadOptions{}); err != nil {
		return err
	}
	return t.Fix(ctx, destDir)
}

// Fix renames the payload binary to the exposed agy command.
// It is idempotent: an existing agy is left alone.
func (t *antigravityCLITool) Fix(ctx context.Context, destDir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := lewpath.Open(destDir)
	if err != nil {
		return err
	}
	defer root.Close()

	goos, _ := install.Host(t.goos, t.goarch)
	target := lewpath.New(antigravityBinaryName(goos))
	exists, err := target.Exists(root)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	for _, name := range []string{"antigravity", "cli"} {
		source := lewpath.New(name)
		exists, err := source.Exists(root)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		if err := source.Rename(root, target); err != nil {
			return err
		}
		return target.Chmod(root, 0o755)
	}
	return fmt.Errorf("%w: %s", ErrAntigravityBinaryNotFound, destDir)
}

func (t *antigravityCLITool) EnsureBinary(ctx context.Context, version, cmdName, destDir string) (string, error) {
	return tool.EnsureBinaryNamed(destDir, cmdName, "agy", "antigravity-cli", func() error {
		return t.Install(ctx, version, destDir)
	})
}

func (t *antigravityCLITool) InstallChecks() []tool.Check {
	return tool.Checks(tool.Binary("agy"))
}

func (t *antigravityCLITool) manifest(ctx context.Context) (antigravityManifest, error) {
	platform, err := t.platform()
	if err != nil {
		return antigravityManifest{}, err
	}
	body, err := t.fetch(ctx, fmt.Sprintf("%s/manifests/%s.json", t.manifestBase(), platform))
	if err != nil {
		return antigravityManifest{}, err
	}
	return parseAntigravityManifest(body)
}

func (t *antigravityCLITool) platform() (string, error) {
	goos, goarch := install.Host(t.goos, t.goarch)
	musl := false
	if goos == "linux" {
		musl = t.hostIsMusl()
	}
	return antigravityPlatform(goos, goarch, musl)
}

func (t *antigravityCLITool) hostIsMusl() bool {
	if t.isMusl != nil {
		return t.isMusl()
	}
	for _, path := range []string{
		"/lib/libc.musl-x86_64.so.1",
		"/lib/libc.musl-aarch64.so.1",
		"/lib/ld-musl-x86_64.so.1",
		"/lib/ld-musl-aarch64.so.1",
	} {
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	return false
}

func (t *antigravityCLITool) manifestBase() string {
	base := strings.TrimSpace(t.baseURL)
	if base == "" {
		base = antigravityManifestBaseURL
	}
	return strings.TrimRight(base, "/")
}

func (t *antigravityCLITool) fetch(ctx context.Context, rawURL string) ([]byte, error) {
	return install.GetBytesOr(ctx, rawURL, t.fetchURL)
}

// antigravityPlatform maps GOOS/GOARCH to the manifest platform name.
// Linux splits on musl; Android, Darwin, and Windows use the plain pair.
func antigravityPlatform(goos, goarch string, musl bool) (string, error) {
	switch goarch {
	case "amd64", "arm64":
	default:
		return "", fmt.Errorf("%w: %s/%s", install.ErrNoPlatformArtifact, goos, goarch)
	}
	switch goos {
	case "linux":
		if musl {
			return "linux_" + goarch + "_musl", nil
		}
		return "linux_" + goarch, nil
	case "android", "darwin", "windows":
		return goos + "_" + goarch, nil
	default:
		return "", fmt.Errorf("%w: %s/%s", install.ErrNoPlatformArtifact, goos, goarch)
	}
}

func parseAntigravityManifest(body []byte) (antigravityManifest, error) {
	var manifest antigravityManifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return antigravityManifest{}, errs.Wrap(errs.ErrSyntax, "parse antigravity-cli manifest", err)
	}
	manifest.Version = strings.TrimSpace(manifest.Version)
	manifest.URL = strings.TrimSpace(manifest.URL)
	manifest.SHA512 = strings.TrimSpace(manifest.SHA512)
	if manifest.Version == "" {
		return antigravityManifest{}, ErrEmptyAntigravityManifestVersion
	}
	if manifest.URL == "" {
		return antigravityManifest{}, ErrMissingAntigravityManifestURL
	}
	if manifest.SHA512 == "" {
		return antigravityManifest{}, ErrMissingAntigravityManifestSHA512
	}
	return manifest, nil
}

func normalizeAntigravityVersion(version string) string {
	return install.NormalizeVPrefixed(version)
}

// antigravityBinaryName is the command the payload is exposed as.
func antigravityBinaryName(goos string) string {
	if goos == "windows" {
		return "agy.exe"
	}
	return "agy"
}

// isAntigravityTarGz mirrors the installer: only .tar.gz payloads are archives.
func isAntigravityTarGz(rawURL string) bool {
	return strings.Contains(strings.ToLower(rawURL), ".tar.gz")
}

var _ tool.ArtifactTool = (*antigravityCLITool)(nil)
var _ tool.BinaryTool = (*antigravityCLITool)(nil)
var _ tool.Checker = (*antigravityCLITool)(nil)
var _ tool.Fixer = (*antigravityCLITool)(nil)
var _ tool.Pinner = (*antigravityCLITool)(nil)
