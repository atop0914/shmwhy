//go:build !linux

package procfs

import (
	"errors"
	"os"
)

// entryMeta has no portable implementation: inode, device number, owner and
// link count are Linux stat metadata. On other systems it fails explicitly
// instead of returning zeros that would look like real identities.
func entryMeta(_ os.FileInfo) (ino, dev uint64, uid uint32, nlink uint64, err error) {
	return 0, 0, 0, 0, errors.New("file metadata (inode/device/owner/nlink) is only implemented on Linux")
}
