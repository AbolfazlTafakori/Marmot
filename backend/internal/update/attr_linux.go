package update

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// copyAttributes gives to the owner and file capabilities of from.
func copyAttributes(from, to string) error {
	var st unix.Stat_t
	if err := unix.Stat(from, &st); err != nil {
		return err
	}
	if err := os.Chown(to, int(st.Uid), int(st.Gid)); err != nil && !errors.Is(err, unix.EPERM) {
		return err
	}
	buf := make([]byte, 256)
	n, err := unix.Getxattr(from, "security.capability", buf)
	if err != nil {
		return nil // none set, or the file system has none
	}
	return unix.Setxattr(to, "security.capability", buf[:n], 0)
}
