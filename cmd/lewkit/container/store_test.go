package container

import (
	"testing"
	"time"

	"github.com/lewtec/lewkit/x/errs"
	"github.com/stretchr/testify/require"
)

func TestStoreContainers(t *testing.T) {
	store := &Store{Root: t.TempDir()}
	first := Container{ID: "aaaa1111", Name: "web", Created: time.Now()}
	second := Container{ID: "bbbb2222", Name: "db", Created: time.Now().Add(time.Second)}
	require.NoError(t, store.CreateContainer(first))
	require.NoError(t, store.CreateContainer(second))
	containers, err := store.Containers()
	require.NoError(t, err)
	require.Len(t, containers, 2)
	require.Equal(t, "web", containers[0].Name)
	found, dir, err := store.FindContainer("web")
	require.NoError(t, err)
	require.Equal(t, "aaaa1111", found.ID)
	require.Equal(t, store.ContainerDir(first), dir)
	found, _, err = store.FindContainer("bbbb")
	require.NoError(t, err)
	require.Equal(t, "db", found.Name)
	_, _, err = store.FindContainer("missing")
	require.ErrorIs(t, err, ErrContainerNotFound)
	require.ErrorIs(t, err, errs.ErrNotFound)
}

func TestStoreDuplicateContainer(t *testing.T) {
	store := &Store{Root: t.TempDir()}
	require.NoError(t, store.CreateContainer(Container{ID: "one", Name: "web"}))
	err := store.CreateContainer(Container{ID: "two", Name: "web"})
	require.ErrorIs(t, err, ErrContainerExists)
	err = store.CreateContainer(Container{ID: "one", Name: "other"})
	require.ErrorIs(t, err, ErrContainerExists)
}

func TestStoreRemoveContainer(t *testing.T) {
	store := &Store{Root: t.TempDir()}
	container := Container{ID: "aaaa1111", Name: "web"}
	require.NoError(t, store.CreateContainer(container))
	require.NoError(t, store.RemoveContainer(container))
	_, _, err := store.FindContainer(container.ID)
	require.ErrorIs(t, err, ErrContainerNotFound)
}

func TestStoreImages(t *testing.T) {
	store := &Store{Root: t.TempDir()}
	require.NoError(t, store.SaveImage(Image{Reference: "docker.io/library/alpine:latest", Digest: "sha256:abc", Rootfs: "/x"}))
	images, err := store.Images()
	require.NoError(t, err)
	require.Len(t, images, 1)
	require.Equal(t, "sha256:abc", images[0].Digest)
	image, err := store.FindImage(t.Context(), "alpine")
	require.NoError(t, err)
	require.Equal(t, "sha256:abc", image.Digest)
	_, err = store.FindImage(t.Context(), "missing")
	require.ErrorIs(t, err, ErrImageNotFound)
	err = store.SaveImage(Image{})
	require.ErrorIs(t, err, errs.ErrRequired)
}

func TestImageKey(t *testing.T) {
	require.Equal(t, "docker.io_library_alpine_latest", imageKey("docker.io/library/alpine:latest"))
	require.Equal(t, "ghcr.io_team_app_v1", imageKey("ghcr.io/team/app:v1"))
}
