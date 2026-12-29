package volumecopy

const (
	// memoryBase is what the program needs with few files: its code, the
	// connection and its buffers, one folder's names, and the kernel's part.
	memoryBase = 96 << 20
	// memoryItem is what the old side's second look needs for each item: 16
	// bytes, and as much again and a quarter while the list grows.
	memoryItem = 36
)

// Memory is what a container needs for a copy of at most items items: its
// memory in MB, and the number of bytes for GOMEMLIMIT, at which Go cleans up
// more often. The part between them is for what Go does not count.
func Memory(items int) (mb int, goLimit int64) {
	need := int64(memoryBase) + int64(items)*memoryItem
	mb = int((need + 1<<20 - 1) >> 20)
	return mb, int64(mb) << 20 / 5 * 4
}
