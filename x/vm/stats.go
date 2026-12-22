package vm

// Stats is how the guest's kernel uses its memory, in bytes.
type Stats struct {
	// Total is the memory that the kernel manages.
	Total uint64
	// Free is memory that nothing uses.
	Free uint64
	// Available is how much more the guest's programs could have
	// without swapping.
	Available uint64
	// Caches is the page cache: what the kernel keeps of files.
	Caches uint64
	// Faults counts page faults, and MajorFaults those of them that read
	// from a disk or a share.
	Faults      uint64
	MajorFaults uint64
	// OOMKills counts the programs that the kernel ended because memory
	// ran out.
	OOMKills uint64
	// AllocStalls counts the allocations that waited for reclaim.
	AllocStalls uint64
	// SwapIn and SwapOut are how much the guest read from its swap and
	// wrote to it.
	SwapIn  uint64
	SwapOut uint64
}

// Used is the memory that the guest holds: everything but what is free.
func (s Stats) Used() uint64 {
	return s.Total - s.Free
}
