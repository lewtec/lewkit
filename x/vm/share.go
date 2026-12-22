package vm

// Share is a host directory that the guest mounts by tag.
type Share struct {
	// Tag names the share in the guest: mount -t virtiofs TAG DIR.
	Tag string
	// Path is the host directory.
	Path string
	// ReadOnly keeps the guest from writing to the share.
	ReadOnly bool
}
