//go:build linux

package procfs

import (
	"errors"
	"os"
	"syscall"
)

// entryMeta extracts the identity metadata (inode, device, owner, link
// count) from an os.FileInfo. os.ReadDir reports the entry itself, so a
// symlink is described by the link and never followed.
func entryMeta(info os.FileInfo) (ino, dev uint64, uid uint32, nlink uint64, err error) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return 0, 0, 0, 0, errors.New("file info carries no syscall.Stat_t metadata")
	}
	return uint64(st.Ino), uint64(st.Dev), uint32(st.Uid), uint64(st.Nlink), nil
}
