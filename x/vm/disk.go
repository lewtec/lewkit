package vm

// Disk is one guest block device.
type Disk struct {
	// Path is the host file or device.
	Path string
	// Format is how the file is encoded.
	Format DiskFormat
	// ReadOnly presents the disk read-only to the guest.
	ReadOnly bool
	// Size is the capacity in bytes, 0 for the file's size.
	Size int64
}

// DiskFormat is the encoding of a disk file.
//
//lewkit:enum
type DiskFormat string

// The disk formats.
const (
	DiskFormatRaw   DiskFormat = "raw"
	DiskFormatQCOW2 DiskFormat = "qcow2"
)
