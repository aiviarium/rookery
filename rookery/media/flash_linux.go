package media

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// deviceNumbers are a block device's major and minor numbers.
func deviceNumbers(st os.FileInfo) (major, minor uint32, err error) {
	rdev := uint64(st.Sys().(*syscall.Stat_t).Rdev)
	return unix.Major(rdev), unix.Minor(rdev), nil
}

// dropCache drops a device's pages from the page cache, so a read back
// reads the device.
func dropCache(f *os.File) { _ = unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED) }
