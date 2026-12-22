package container

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/lewtec/lewkit/x/errs"
)

// ErrLayer means an image layer could not be read or unpacked.
var ErrLayer = errs.Wrap(errs.ErrInvalid, "image layer")

// Reference is a parsed image reference.
type Reference struct {
	// Registry is the registry host, such as docker.io.
	Registry string
	// Repository is the image name, such as library/alpine.
	Repository string
	// Tag is the tag, empty when Digest is set.
	Tag string
	// Digest is the content digest, such as sha256:...
	Digest string
}

// String is the reference's canonical form.
func (r Reference) String() string {
	name := r.Registry + "/" + r.Repository
	if r.Digest != "" {
		return name + "@" + r.Digest
	}
	return name + ":" + r.Tag
}

// ParseReference parses "alpine", "alpine:3.20", "ghcr.io/team/app:v1",
// or a digest reference, and fills in the registry, namespace, and tag
// that Docker would.
func ParseReference(text string) (Reference, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Reference{}, fmt.Errorf("%w: empty", ErrInvalidReference)
	}
	reference := Reference{}
	name := text
	if at := strings.LastIndex(name, "@"); at >= 0 {
		reference.Digest = name[at+1:]
		name = name[:at]
		if reference.Digest == "" {
			return Reference{}, fmt.Errorf("%w: %s", ErrInvalidReference, text)
		}
	}
	if name == "" {
		return Reference{}, fmt.Errorf("%w: %s", ErrInvalidReference, text)
	}
	slash := strings.LastIndex(name, "/")
	if colon := strings.LastIndex(name, ":"); colon > slash {
		reference.Tag = name[colon+1:]
		name = name[:colon]
		if reference.Tag == "" {
			return Reference{}, fmt.Errorf("%w: %s", ErrInvalidReference, text)
		}
	}
	if reference.Digest == "" && reference.Tag == "" {
		reference.Tag = "latest"
	}
	parts := strings.Split(name, "/")
	if len(parts) > 1 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		reference.Registry = parts[0]
		parts = parts[1:]
	} else {
		reference.Registry = "docker.io"
	}
	if reference.Registry == "index.docker.io" {
		reference.Registry = "docker.io"
	}
	reference.Repository = strings.Join(parts, "/")
	if reference.Registry == "docker.io" && !strings.Contains(reference.Repository, "/") {
		reference.Repository = "library/" + reference.Repository
	}
	for _, part := range strings.Split(reference.Repository, "/") {
		if part == "" || strings.ContainsAny(part, " \t") {
			return Reference{}, fmt.Errorf("%w: %s", ErrInvalidReference, text)
		}
	}
	return reference, nil
}

// registry is a client for one image's registry.
type registry struct {
	reference Reference
	client    *http.Client
	token     string
}

// newRegistry returns a client for the reference's registry.
func newRegistry(reference Reference) *registry {
	return &registry{
		reference: reference,
		client:    &http.Client{Timeout: 5 * time.Minute},
	}
}

// baseURL is the registry's root, with plain HTTP for a local registry.
// Docker's API is at registry-1.docker.io, not at the docker.io name that
// references use.
func (r *registry) baseURL() string {
	scheme := "https"
	host := r.reference.Registry
	switch host {
	case "docker.io", "index.docker.io":
		host = "registry-1.docker.io"
	}
	if strings.HasPrefix(host, "localhost") || strings.HasPrefix(host, "127.0.0.1") {
		scheme = "http"
	}
	return scheme + "://" + host
}

// do sends request, and when the registry asks for a token, gets one and
// sends it again.
func (r *registry) do(request *http.Request) (*http.Response, error) {
	response, err := r.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	if response.StatusCode != http.StatusUnauthorized {
		return response, nil
	}
	challenge := response.Header.Get("WWW-Authenticate")
	response.Body.Close()
	if err := r.authorize(request.Context(), challenge); err != nil {
		return nil, err
	}
	second := request.Clone(request.Context())
	second.Header.Set("Authorization", "Bearer "+r.token)
	response, err = r.client.Do(second)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	return response, nil
}

// authorize asks the challenge's realm for a pull token.
func (r *registry) authorize(ctx context.Context, challenge string) error {
	scheme, params := parseChallenge(challenge)
	if !strings.EqualFold(scheme, "Bearer") {
		return fmt.Errorf("%w: registry auth %q", errs.ErrUnsupported, scheme)
	}
	realm := params["realm"]
	if realm == "" {
		return fmt.Errorf("%w: registry challenge", errs.ErrInvalid)
	}
	query := url.Values{}
	if service := params["service"]; service != "" {
		query.Set("service", service)
	}
	scope := params["scope"]
	if scope == "" {
		scope = "repository:" + r.reference.Repository + ":pull"
	}
	query.Set("scope", scope)
	address := realm
	if encoded := query.Encode(); encoded != "" {
		separator := "?"
		if strings.Contains(realm, "?") {
			separator = "&"
		}
		address += separator + encoded
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return fmt.Errorf("%w: %w", errs.ErrInvalid, err)
	}
	response, err := r.client.Do(request)
	if err != nil {
		return fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: registry token: %s", errs.ErrUnavailable, response.Status)
	}
	var token struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&token); err != nil {
		return fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	r.token = token.Token
	if r.token == "" {
		r.token = token.AccessToken
	}
	if r.token == "" {
		return fmt.Errorf("%w: registry token", errs.ErrUnavailable)
	}
	return nil
}

// parseChallenge reads a WWW-Authenticate value into its scheme and
// parameters, such as Bearer realm="https://auth.example/token".
func parseChallenge(text string) (string, map[string]string) {
	scheme, rest, _ := strings.Cut(strings.TrimSpace(text), " ")
	params := map[string]string{}
	for {
		rest = strings.TrimLeft(rest, " ,")
		if rest == "" {
			return scheme, params
		}
		key, value, ok := strings.Cut(rest, "=")
		if !ok {
			return scheme, params
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if strings.HasPrefix(value, "\"") {
			value = value[1:]
			end := strings.IndexByte(value, '"')
			if end < 0 {
				params[key] = value
				return scheme, params
			}
			params[key] = value[:end]
			rest = value[end+1:]
			continue
		}
		if comma := strings.IndexByte(value, ','); comma >= 0 {
			params[key] = value[:comma]
			rest = value[comma:]
			continue
		}
		params[key] = value
		rest = ""
	}
}

// manifestIndex is an image index: one manifest for each platform.
type manifestIndex struct {
	Manifests []struct {
		MediaType string `json:"mediaType"`
		Digest    string `json:"digest"`
		Platform  struct {
			Architecture string `json:"architecture"`
			OS           string `json:"os"`
		} `json:"platform"`
	} `json:"manifests"`
}

// manifest describes one image: its config and layers.
type manifest struct {
	Config struct {
		Digest string `json:"digest"`
	} `json:"config"`
	Layers []struct {
		MediaType string `json:"mediaType"`
		Digest    string `json:"digest"`
	} `json:"layers"`
}

// imageConfig is the image's runtime configuration.
type imageConfig struct {
	Architecture string `json:"architecture"`
	OS           string `json:"os"`
	Config       struct {
		Env        []string `json:"Env"`
		Entrypoint []string `json:"Entrypoint"`
		Cmd        []string `json:"Cmd"`
		WorkingDir string   `json:"WorkingDir"`
		User       string   `json:"User"`
	} `json:"config"`
}

// manifestBody fetches a manifest or index by tag or digest, and returns
// it with its digest.
func (r *registry) manifestBody(ctx context.Context, target string) ([]byte, string, error) {
	address := r.baseURL() + "/v2/" + r.reference.Repository + "/manifests/" + target
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %w", errs.ErrInvalid, err)
	}
	request.Header.Set("Accept", strings.Join([]string{
		"application/vnd.oci.image.index.v1+json",
		"application/vnd.docker.distribution.manifest.list.v2+json",
		"application/vnd.oci.image.manifest.v1+json",
		"application/vnd.docker.distribution.manifest.v2+json",
	}, ", "))
	response, err := r.do(request)
	if err != nil {
		return nil, "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("%w: manifest %s: %s", errs.ErrUnavailable, target, response.Status)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return nil, "", fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	digest := response.Header.Get("Docker-Content-Digest")
	if digest == "" {
		sum := sha256.Sum256(body)
		digest = "sha256:" + hex.EncodeToString(sum[:])
	}
	return body, digest, nil
}

// resolveManifest returns the image manifest, following an index to this
// host's platform.
func (r *registry) resolveManifest(ctx context.Context, body []byte, digest string) (manifest, string, error) {
	var index manifestIndex
	if err := json.Unmarshal(body, &index); err == nil && len(index.Manifests) > 0 {
		chosen := ""
		for _, entry := range index.Manifests {
			if entry.Platform.OS == "linux" && entry.Platform.Architecture == runtime.GOARCH {
				chosen = entry.Digest
				break
			}
		}
		if chosen == "" {
			for _, entry := range index.Manifests {
				if entry.Platform.OS == "linux" {
					chosen = entry.Digest
					break
				}
			}
		}
		if chosen == "" {
			return manifest{}, "", fmt.Errorf("%w: image for linux/%s", errs.ErrNotFound, runtime.GOARCH)
		}
		var err error
		body, digest, err = r.manifestBody(ctx, chosen)
		if err != nil {
			return manifest{}, "", err
		}
	}
	var image manifest
	if err := json.Unmarshal(body, &image); err != nil {
		return manifest{}, "", fmt.Errorf("%w: %w", errs.ErrInvalid, err)
	}
	if len(image.Layers) == 0 {
		return manifest{}, "", fmt.Errorf("%w: manifest has no layers", errs.ErrInvalid)
	}
	return image, digest, nil
}

// blob opens one blob of the repository.
func (r *registry) blob(ctx context.Context, digest string) (io.ReadCloser, error) {
	address := r.baseURL() + "/v2/" + r.reference.Repository + "/blobs/" + digest
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errs.ErrInvalid, err)
	}
	response, err := r.do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, fmt.Errorf("%w: blob %s: %s", errs.ErrUnavailable, digest, response.Status)
	}
	return response.Body, nil
}

// imageConfig reads the image's runtime configuration blob.
func (r *registry) imageConfig(ctx context.Context, digest string) (imageConfig, error) {
	body, err := r.blob(ctx, digest)
	if err != nil {
		return imageConfig{}, err
	}
	defer body.Close()
	var config imageConfig
	if err := json.NewDecoder(io.LimitReader(body, 4<<20)).Decode(&config); err != nil {
		return imageConfig{}, fmt.Errorf("%w: %w", errs.ErrInvalid, err)
	}
	return config, nil
}

// Pull downloads an image and unpacks its layers into the store. A
// reference without a tag is "latest"; an index is resolved to this
// host's platform.
func (s *Store) Pull(ctx context.Context, text string) (Image, error) {
	reference, err := ParseReference(text)
	if err != nil {
		return Image{}, err
	}
	client := newRegistry(reference)
	target := reference.Digest
	if target == "" {
		target = reference.Tag
	}
	body, digest, err := client.manifestBody(ctx, target)
	if err != nil {
		return Image{}, err
	}
	imageManifest, digest, err := client.resolveManifest(ctx, body, digest)
	if err != nil {
		return Image{}, err
	}
	config, err := client.imageConfig(ctx, imageManifest.Config.Digest)
	if err != nil {
		return Image{}, err
	}
	directory := s.imageDir(reference.String())
	rootfs := filepath.Join(directory, "rootfs")
	if err := os.RemoveAll(directory); err != nil {
		return Image{}, fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	if err := os.MkdirAll(rootfs, 0o755); err != nil {
		return Image{}, fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	fail := func(err error) (Image, error) {
		os.RemoveAll(directory)
		return Image{}, err
	}
	for _, layer := range imageManifest.Layers {
		blob, err := client.blob(ctx, layer.Digest)
		if err != nil {
			return fail(err)
		}
		err = unpackLayer(rootfs, blob, layer.MediaType)
		blob.Close()
		if err != nil {
			return fail(err)
		}
	}
	image := Image{
		Reference:  reference.String(),
		Digest:     digest,
		Entrypoint: config.Config.Entrypoint,
		Cmd:        config.Config.Cmd,
		Env:        config.Config.Env,
		WorkingDir: config.Config.WorkingDir,
		User:       config.Config.User,
		Rootfs:     rootfs,
	}
	if err := s.SaveImage(image); err != nil {
		return fail(err)
	}
	return image, nil
}

// decompress returns the layer's tar stream, gunzipped when it is gzip.
func decompress(body io.Reader, mediaType string) (io.Reader, func(), error) {
	buffered := bufio.NewReader(body)
	closeReader := func() {}
	switch {
	case strings.HasSuffix(mediaType, "+gzip"), strings.HasSuffix(mediaType, ".gzip"):
		reader, err := gzip.NewReader(buffered)
		if err != nil {
			return nil, closeReader, fmt.Errorf("%w: %w", ErrLayer, err)
		}
		return reader, func() { reader.Close() }, nil
	case strings.HasSuffix(mediaType, "+zstd"):
		return nil, closeReader, fmt.Errorf("%w: zstd layer", errs.ErrUnsupported)
	default:
		return buffered, closeReader, nil
	}
}

// unpackLayer writes one layer's entries under rootfs, applying whiteouts.
func unpackLayer(rootfs string, body io.Reader, mediaType string) error {
	reader, closeReader, err := decompress(body, mediaType)
	if err != nil {
		return err
	}
	defer closeReader()
	archive := tar.NewReader(reader)
	for {
		header, err := archive.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w: %w", ErrLayer, err)
		}
		name := path.Clean(strings.TrimPrefix(header.Name, "/"))
		if name == "." || name == "" {
			continue
		}
		if name == ".." || strings.HasPrefix(name, "../") {
			return fmt.Errorf("%w: path %q", ErrLayer, header.Name)
		}
		dir, base := path.Split(name)
		if base == ".wh..wh..opq" {
			if err := clearDir(rootfs, dir); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(base, ".wh.") {
			target, err := layerPath(rootfs, path.Join(dir, strings.TrimPrefix(base, ".wh.")))
			if err != nil {
				return err
			}
			if err := os.RemoveAll(target); err != nil {
				return fmt.Errorf("%w: %w", ErrLayer, err)
			}
			continue
		}
		target, err := layerPath(rootfs, name)
		if err != nil {
			return err
		}
		if err := writeEntry(rootfs, target, header, archive); err != nil {
			return err
		}
	}
}

// writeEntry writes one tar entry at target.
func writeEntry(rootfs, target string, header *tar.Header, body io.Reader) error {
	mode := os.FileMode(header.Mode) & os.ModePerm
	switch header.Typeflag {
	case tar.TypeDir:
		if err := os.MkdirAll(target, mode|0o700); err != nil {
			return fmt.Errorf("%w: %w", ErrLayer, err)
		}
	case tar.TypeReg:
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return fmt.Errorf("%w: %w", ErrLayer, err)
		}
		file, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrLayer, err)
		}
		if _, err := io.Copy(file, body); err != nil {
			file.Close()
			return fmt.Errorf("%w: %w", ErrLayer, err)
		}
		if err := file.Close(); err != nil {
			return fmt.Errorf("%w: %w", ErrLayer, err)
		}
	case tar.TypeSymlink:
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return fmt.Errorf("%w: %w", ErrLayer, err)
		}
		os.Remove(target)
		if err := os.Symlink(header.Linkname, target); err != nil {
			return fmt.Errorf("%w: %w", ErrLayer, err)
		}
	case tar.TypeLink:
		link, err := layerPath(rootfs, header.Linkname)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return fmt.Errorf("%w: %w", ErrLayer, err)
		}
		os.Remove(target)
		if err := os.Link(link, target); err != nil {
			return fmt.Errorf("%w: %w", ErrLayer, err)
		}
	case tar.TypeFifo:
		// A FIFO needs no content, and mkfifo is not portable here.
		return nil
	default:
		// Devices and sockets are the guest's /dev, not the image's.
		return nil
	}
	return nil
}

// layerPath joins name to root, resolving every symbolic link on the way
// inside root. The last element is not resolved, so an entry replaces a
// link at its own name instead of writing through it. A path that would
// leave root is an error.
func layerPath(root, name string) (string, error) {
	cleaned := path.Clean("/" + name)
	parts := strings.Split(strings.TrimPrefix(cleaned, "/"), "/")
	if len(parts) == 1 && parts[0] == "" {
		return root, nil
	}
	last := parts[len(parts)-1]
	stack, err := resolvePath(root, parts[:len(parts)-1], name)
	if err != nil {
		return "", err
	}
	switch last {
	case "", ".":
	case "..":
		if len(stack) == 0 {
			return "", fmt.Errorf("%w: path %q leaves the image", ErrLayer, name)
		}
		stack = stack[:len(stack)-1]
	default:
		stack = append(stack, last)
	}
	return filepath.Join(append([]string{root}, stack...)...), nil
}

// resolvePath turns parts into a component stack under root, following
// symbolic links. Links are followed inside root: an absolute target
// starts again at root, and ".." above it is an error.
func resolvePath(root string, parts []string, name string) ([]string, error) {
	stack := []string{}
	for i := 0; i < len(parts); i++ {
		switch parts[i] {
		case "", ".":
			continue
		case "..":
			if len(stack) == 0 {
				return nil, fmt.Errorf("%w: path %q leaves the image", ErrLayer, name)
			}
			stack = stack[:len(stack)-1]
			continue
		}
		candidate := filepath.Join(append([]string{root}, append(stack, parts[i])...)...)
		info, err := os.Lstat(candidate)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			if err != nil && !os.IsNotExist(err) {
				return nil, fmt.Errorf("%w: %w", ErrLayer, err)
			}
			stack = append(stack, parts[i])
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrLayer, err)
		}
		link, err := os.Readlink(candidate)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrLayer, err)
		}
		link = filepath.ToSlash(link)
		if path.IsAbs(link) {
			stack = stack[:0]
		}
		parts = append(strings.Split(link, "/"), parts[i+1:]...)
		i = -1
	}
	return stack, nil
}

// clearDir empties a directory of the image, for an opaque whiteout.
func clearDir(root, dir string) error {
	target, err := layerPath(root, dir)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(target)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrLayer, err)
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(target, entry.Name())); err != nil {
			return fmt.Errorf("%w: %w", ErrLayer, err)
		}
	}
	return nil
}
