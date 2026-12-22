package container

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/lewtec/lewkit/x/driver/dirs"
	"github.com/lewtec/lewkit/x/errs"
)

// appID is the data directory name for this command.
const appID = "br.tec.lew.container"

// Store is the on-disk state under the app's data directory.
type Store struct {
	// Root holds images and containers.
	Root string
}

// Image is one unpacked OCI image.
type Image struct {
	Reference  string   `json:"reference"`
	Digest     string   `json:"digest"`
	Entrypoint []string `json:"entrypoint,omitempty"`
	Cmd        []string `json:"cmd,omitempty"`
	Env        []string `json:"env,omitempty"`
	WorkingDir string   `json:"working_dir,omitempty"`
	User       string   `json:"user,omitempty"`
	Rootfs     string   `json:"rootfs"`
}

// Volume is one host path in the guest.
type Volume struct {
	Host     string `json:"host"`
	Guest    string `json:"guest"`
	ReadOnly bool   `json:"read_only,omitempty"`
}

// Port is one published port.
type Port struct {
	Protocol    string `json:"protocol"`
	HostAddress string `json:"host_address"`
	GuestPort   uint16 `json:"guest_port"`
}

// Container is one created container.
type Container struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Image       string    `json:"image"`
	Argv        []string  `json:"argv"`
	Env         []string  `json:"env,omitempty"`
	Workdir     string    `json:"workdir,omitempty"`
	Volumes     []Volume  `json:"volumes,omitempty"`
	Ports       []Port    `json:"ports,omitempty"`
	Interactive bool      `json:"interactive,omitempty"`
	TTY         bool      `json:"tty,omitempty"`
	Remove      bool      `json:"remove,omitempty"`
	Detached    bool      `json:"detached,omitempty"`
	Created     time.Time `json:"created"`
	Memory      int64     `json:"memory,omitempty"`
	CPUs        int       `json:"cpus,omitempty"`
}

// OpenStore returns the store under the app's data directory.
func OpenStore(ctx context.Context) (*Store, error) {
	tree, err := dirs.Resolve(ctx, appID)
	if err != nil {
		return nil, err
	}
	root := filepath.Join(tree.Data, "store")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	return &Store{Root: root}, nil
}

// newID returns a random container or image id.
func newID() (string, error) {
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	return hex.EncodeToString(raw[:]), nil
}

// imageKey turns a reference into one path element.
func imageKey(reference string) string {
	var key strings.Builder
	for _, r := range reference {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			key.WriteRune(r)
		default:
			key.WriteByte('_')
		}
	}
	return key.String()
}

func (s *Store) imagesDir() string     { return filepath.Join(s.Root, "images") }
func (s *Store) containersDir() string { return filepath.Join(s.Root, "containers") }

// imageDir is the directory of one image.
func (s *Store) imageDir(reference string) string {
	return filepath.Join(s.imagesDir(), imageKey(reference))
}

// ContainerDir is the directory of one container.
func (s *Store) ContainerDir(container Container) string {
	return filepath.Join(s.containersDir(), container.ID)
}

// StateDir is the container's writable state in the guest.
func (s *Store) StateDir(container Container) string {
	return filepath.Join(s.ContainerDir(container), "state")
}

// SocketPath is the container daemon's control socket.
func (s *Store) SocketPath(container Container) string {
	return filepath.Join(s.ContainerDir(container), "control.sock")
}

// LogPath is the console log of one container.
func (s *Store) LogPath(container Container) string {
	return filepath.Join(s.ContainerDir(container), "console.log")
}

// ExitPath is the file that the guest entrypoint writes its exit code to.
func (s *Store) ExitPath(container Container) string {
	return filepath.Join(s.StateDir(container), "exit")
}

// writeJSON writes value to path as indented JSON.
func writeJSON(path string, value any) error {
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	body = append(body, '\n')
	if err := os.WriteFile(path, body, 0o600); err != nil {
		return fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	return nil
}

// readJSON reads path into value.
func readJSON(path string, value any) error {
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, value); err != nil {
		return fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	return nil
}

// isNotFound reports whether err means that a stored object is missing.
func isNotFound(err error) bool {
	return errors.Is(err, errs.ErrNotFound)
}

// CreateContainer records a new container. Its id and name must be free.
func (s *Store) CreateContainer(container Container) error {
	if container.ID == "" || container.Name == "" {
		return fmt.Errorf("%w: container id and name", errs.ErrRequired)
	}
	containers, err := s.Containers()
	if err != nil {
		return err
	}
	for _, existing := range containers {
		if existing.ID == container.ID {
			return fmt.Errorf("%w: %s", ErrContainerExists, container.ID)
		}
		if existing.Name == container.Name {
			return fmt.Errorf("%w: name %s", ErrContainerExists, container.Name)
		}
	}
	if err := os.MkdirAll(s.StateDir(container), 0o700); err != nil {
		return fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	return writeJSON(filepath.Join(s.ContainerDir(container), "container.json"), container)
}

// FindContainer returns the container with that id, id prefix, or name,
// and its directory.
func (s *Store) FindContainer(idOrName string) (Container, string, error) {
	if idOrName == "" {
		return Container{}, "", fmt.Errorf("%w: empty id or name", ErrContainerNotFound)
	}
	containers, err := s.Containers()
	if err != nil {
		return Container{}, "", err
	}
	for _, container := range containers {
		if container.ID == idOrName {
			return container, s.ContainerDir(container), nil
		}
	}
	for _, container := range containers {
		if container.Name == idOrName {
			return container, s.ContainerDir(container), nil
		}
	}
	for _, container := range containers {
		if strings.HasPrefix(container.ID, idOrName) {
			return container, s.ContainerDir(container), nil
		}
	}
	return Container{}, "", fmt.Errorf("%w: %s", ErrContainerNotFound, idOrName)
}

// Containers lists the containers, oldest first.
func (s *Store) Containers() ([]Container, error) {
	entries, err := os.ReadDir(s.containersDir())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	containers := make([]Container, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		var container Container
		err := readJSON(filepath.Join(s.containersDir(), entry.Name(), "container.json"), &container)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		container.ID = entry.Name()
		containers = append(containers, container)
	}
	sort.Slice(containers, func(i, j int) bool { return containers[i].Created.Before(containers[j].Created) })
	return containers, nil
}

// RemoveContainer deletes a container and its state.
func (s *Store) RemoveContainer(container Container) error {
	if err := os.RemoveAll(s.ContainerDir(container)); err != nil {
		return fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	return nil
}

// SaveImage records an unpacked image.
func (s *Store) SaveImage(image Image) error {
	if image.Reference == "" || image.Rootfs == "" {
		return fmt.Errorf("%w: image reference and rootfs", errs.ErrRequired)
	}
	if err := os.MkdirAll(s.imageDir(image.Reference), 0o700); err != nil {
		return fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	return writeJSON(filepath.Join(s.imageDir(image.Reference), "image.json"), image)
}

// FindImage returns the image for a reference, which may be short, such
// as "alpine" for "docker.io/library/alpine:latest".
func (s *Store) FindImage(ctx context.Context, reference string) (Image, error) {
	if err := ctx.Err(); err != nil {
		return Image{}, err
	}
	parsed, err := ParseReference(reference)
	if err != nil {
		return Image{}, err
	}
	var image Image
	err = readJSON(filepath.Join(s.imageDir(parsed.String()), "image.json"), &image)
	if os.IsNotExist(err) {
		return Image{}, fmt.Errorf("%w: %s", ErrImageNotFound, reference)
	}
	if err != nil {
		return Image{}, err
	}
	image.Rootfs = filepath.Join(s.imageDir(parsed.String()), "rootfs")
	return image, nil
}

// Images lists the stored images.
func (s *Store) Images() ([]Image, error) {
	entries, err := os.ReadDir(s.imagesDir())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	images := make([]Image, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		var image Image
		err := readJSON(filepath.Join(s.imagesDir(), entry.Name(), "image.json"), &image)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		image.Rootfs = filepath.Join(s.imagesDir(), entry.Name(), "rootfs")
		images = append(images, image)
	}
	sort.Slice(images, func(i, j int) bool { return images[i].Reference < images[j].Reference })
	return images, nil
}

// RemoveImage deletes an image and its unpacked files.
func (s *Store) RemoveImage(image Image) error {
	if err := os.RemoveAll(s.imageDir(image.Reference)); err != nil {
		return fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	return nil
}

// PIDPath is the file with the pid of the process that runs the container.
func (s *Store) PIDPath(container Container) string {
	return filepath.Join(s.ContainerDir(container), "pid")
}

// ErrorPath is the file with the daemon's start error.
func (s *Store) ErrorPath(container Container) string {
	return filepath.Join(s.ContainerDir(container), "daemon.err")
}

// Running reports whether a process still runs the container.
func (s *Store) Running(container Container) bool {
	pid, err := containerPID(s, container)
	if err != nil {
		return false
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return process.Signal(syscall.Signal(0)) == nil
}

// containerPID is the pid in the container's pid file.
func containerPID(store *Store, container Container) (int, error) {
	body, err := os.ReadFile(store.PIDPath(container))
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrDaemon, err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(body)))
	if err != nil || pid <= 0 {
		return 0, fmt.Errorf("%w: pid %q", ErrDaemon, body)
	}
	return pid, nil
}
