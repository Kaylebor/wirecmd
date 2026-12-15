//go:build linux || darwin

package cli

import (
	"context"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// commandPipeOutput preserves pipe backpressure while bounding the time a
// stalled reader can delay cancellation. Restore the inherited descriptor flags
// after all output forwarding has stopped.
func commandPipeOutput(ctx context.Context, writer io.Writer) (io.Writer, func(), error) {
	noRestore := func() {}
	file, ok := writer.(*os.File)
	if !ok {
		return writer, noRestore, nil
	}
	info, err := file.Stat()
	if err != nil {
		return nil, noRestore, err
	}
	if info.Mode()&os.ModeNamedPipe == 0 {
		return writer, noRestore, nil
	}
	raw, err := file.SyscallConn()
	if err != nil {
		return nil, noRestore, err
	}
	var fd, flags int
	var setupErr error
	err = raw.Control(func(handle uintptr) {
		fd = int(handle)
		flags, setupErr = unix.FcntlInt(handle, unix.F_GETFL, 0)
		if setupErr == nil && flags&unix.O_NONBLOCK == 0 {
			setupErr = unix.SetNonblock(fd, true)
		}
	})
	if err != nil {
		return nil, noRestore, err
	}
	if setupErr != nil {
		return nil, noRestore, setupErr
	}
	restore := noRestore
	if flags&unix.O_NONBLOCK == 0 {
		restore = func() { _ = raw.Control(func(handle uintptr) { _, _ = unix.FcntlInt(handle, unix.F_SETFL, flags) }) }
	}
	return cancellableCommandPipe{ctx: ctx, fd: fd}, restore, nil
}

type cancellableCommandPipe struct {
	ctx context.Context
	fd  int
}

func (pipe cancellableCommandPipe) Write(data []byte) (int, error) {
	written := 0
	for written < len(data) {
		if err := pipe.ctx.Err(); err != nil {
			return written, err
		}
		n, err := unix.Write(pipe.fd, data[written:])
		switch err {
		case nil:
			if n == 0 {
				return written, io.ErrShortWrite
			}
			written += n
		case unix.EINTR:
			continue
		case unix.EAGAIN:
			poll := [1]unix.PollFd{{Fd: int32(pipe.fd), Events: unix.POLLOUT}}
			if _, err := unix.Poll(poll[:], 50); err != nil && err != unix.EINTR {
				return written, err
			}
		default:
			return written, err
		}
	}
	return written, nil
}
