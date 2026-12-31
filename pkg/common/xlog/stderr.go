package xlog

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// RedirectStderr redirects process-wide stderr, including runtime panic output,
// to filename. The application remains responsible for handling shutdown signals.
func RedirectStderr(filename string) error {
	// Own a raw descriptor so a Go file finalizer cannot close stderr when
	// Open returns descriptor 2 because stderr was previously closed.
	fd, err := unix.Open(filename, unix.O_WRONLY|unix.O_APPEND|unix.O_CREAT|unix.O_CLOEXEC, 0644)
	if err != nil {
		return fmt.Errorf("open stderr log: %w", err)
	}
	if fd == unix.Stderr {
		// Stderr must remain available to child processes, just as with Dup2.
		_, err := unix.FcntlInt(uintptr(fd), unix.F_SETFD, 0)
		if err != nil {
			unix.Close(fd)
			return fmt.Errorf("configure stderr: %w", err)
		}
		return nil
	}
	defer unix.Close(fd)

	// Dup2 retains its own descriptor, so the original file can be closed here.
	if err := unix.Dup2(fd, unix.Stderr); err != nil {
		return fmt.Errorf("redirect stderr: %w", err)
	}
	return nil
}
