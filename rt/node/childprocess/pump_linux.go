//go:build linux

package childprocess

import (
	"os"
	"sync"
	"syscall"

	nodestream "scriptgo/rt/node/stream"
)

// pumpAll reads a child's output pipes on one goroutine with epoll, the way
// libuv does: when several pipes are readable, chunks are delivered in the
// order the pipes became readable, so output the child wrote to stdout
// before stderr arrives first.
func pumpAll(files []*os.File, streams []*nodestream.Readable, wg *sync.WaitGroup) {
	if len(files) < 2 {
		pumpEach(files, streams, wg)
		return
	}
	epfd, err := syscall.EpollCreate1(syscall.EPOLL_CLOEXEC)
	if err != nil {
		pumpEach(files, streams, wg)
		return
	}
	byFd := map[int32]int{}
	for i, f := range files {
		fd := int(f.Fd()) // blocking mode: each fd is read only once epoll reports it readable
		ev := syscall.EpollEvent{Events: syscall.EPOLLIN | syscall.EPOLLHUP | syscall.EPOLLERR, Fd: int32(fd)}
		if err := syscall.EpollCtl(epfd, syscall.EPOLL_CTL_ADD, fd, &ev); err != nil {
			syscall.Close(epfd)
			pumpEach(files, streams, wg)
			return
		}
		byFd[int32(fd)] = i
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer syscall.Close(epfd)
		buf := make([]byte, 64*1024)
		events := make([]syscall.EpollEvent, len(files))
		open := len(files)
		for open > 0 {
			n, err := syscall.EpollWait(epfd, events, -1)
			if err == syscall.EINTR {
				continue
			}
			if err != nil {
				break
			}
			for _, ev := range events[:n] {
				i, ok := byFd[ev.Fd]
				if !ok {
					continue
				}
				k, rerr := syscall.Read(int(ev.Fd), buf)
				if rerr == syscall.EINTR || rerr == syscall.EAGAIN {
					continue
				}
				if k > 0 {
					postData(streams[i], buf[:k])
					continue
				}
				// EOF (or a read error): this pipe is done.
				_ = syscall.EpollCtl(epfd, syscall.EPOLL_CTL_DEL, int(ev.Fd), nil)
				delete(byFd, ev.Fd)
				_ = files[i].Close()
				postEnd(streams[i])
				open--
			}
		}
		for fd, i := range byFd {
			_ = syscall.EpollCtl(epfd, syscall.EPOLL_CTL_DEL, int(fd), nil)
			_ = files[i].Close()
			postEnd(streams[i])
		}
	}()
}
