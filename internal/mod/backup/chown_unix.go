package backup

import (
	"io/fs"
	"os"
	"syscall"
)

// chownLike gives path the owner of fi.
func chownLike(path string, fi fs.FileInfo) error {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	return os.Chown(path, int(st.Uid), int(st.Gid))
}
