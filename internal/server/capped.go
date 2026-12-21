package server

import (
	"net"
	"sync"
)

// maxConns is more connections than any machine Spiffa runs on is asked
// for: no cap.
const maxConns = 1 << 20

// capped is a listener of at most cap(taken) connections at once. More wait,
// in the system's queue, where they cost the process no file, until one of
// those closes. The remote listener is capped at half the files the process
// may open (remoteConns): anyone may open connections to it, and without a
// cap they could take every file, and local access with them.
type capped struct {
	net.Listener
	taken  chan struct{}
	closed chan struct{}
	close  func()
}

func newCapped(l net.Listener, most int) *capped {
	c := &capped{Listener: l, taken: make(chan struct{}, most), closed: make(chan struct{})}
	c.close = sync.OnceFunc(func() { close(c.closed) })
	return c
}

func (l *capped) Accept() (net.Conn, error) {
	select {
	case l.taken <- struct{}{}:
	case <-l.closed:
		return nil, net.ErrClosed
	}
	c, err := l.Listener.Accept()
	tcp, ok := c.(*net.TCPConn)
	if err != nil || !ok {
		<-l.taken
		return c, err
	}
	return &cappedConn{TCPConn: tcp, free: sync.OnceFunc(func() { <-l.taken })}, nil
}

func (l *capped) Close() error {
	l.close()
	return l.Listener.Close()
}

// cappedConn is a connection of a capped listener, which frees its place as
// it closes. It stays a TCP connection to net/http, which sends files
// through it and ends its answers as one.
type cappedConn struct {
	*net.TCPConn
	free func()
}

func (c *cappedConn) Close() error {
	defer c.free()
	return c.TCPConn.Close()
}
