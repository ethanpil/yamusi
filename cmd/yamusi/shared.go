package main

import (
	"crypto/tls"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

// firstByteTimeout is how long a client may take to say anything. Browsers open connections ahead
// of time, and some never use them.
const firstByteTimeout = 10 * time.Second

// tlsHandshake is the first byte of every TLS connection. No HTTP request starts with it.
const tlsHandshake = 0x16

// sharedListener serves HTTP and HTTPS on one address. Receivers need plain HTTP, and browsers show
// an error page that nobody can get past if a port doesn't answer HTTPS at all.
type sharedListener struct {
	net.Listener
	config *tls.Config
	ready  chan accepted
	closed chan struct{}

	mu sync.Mutex
	// waiting holds the connections that said nothing yet. It is nil after Close.
	waiting map[net.Conn]bool
}

// accepted is what Accept returns next.
type accepted struct {
	conn net.Conn
	err  error
}

func shareWithTLS(l net.Listener, config *tls.Config) *sharedListener {
	s := &sharedListener{
		Listener: l, config: config,
		ready: make(chan accepted), closed: make(chan struct{}), waiting: map[net.Conn]bool{},
	}
	go s.run()
	return s
}

// run accepts connections. Each one waits for its first byte on its own, so that a silent client
// holds up nobody.
func (s *sharedListener) run() {
	for {
		conn, err := s.Listener.Accept()
		if err != nil {
			// The server waits after errors that pass, such as too many open files.
			if !s.pass(accepted{err: err}) || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		go s.sort(conn)
	}
}

// sort looks at the first byte, and passes the connection on as HTTP or HTTPS.
func (s *sharedListener) sort(conn net.Conn) {
	if !s.wait(conn) {
		_ = conn.Close()
		return
	}
	first := make([]byte, 1)
	err := conn.SetReadDeadline(time.Now().Add(firstByteTimeout))
	if err == nil {
		_, err = io.ReadFull(conn, first)
	}
	if err == nil {
		err = conn.SetReadDeadline(time.Time{})
	}
	s.mu.Lock()
	delete(s.waiting, conn)
	s.mu.Unlock()
	if err != nil {
		_ = conn.Close()
		return
	}
	var sorted net.Conn = &startedConn{Conn: conn, first: first}
	if first[0] == tlsHandshake {
		sorted = tls.Server(sorted, s.config)
	}
	if !s.pass(accepted{conn: sorted}) {
		_ = conn.Close()
	}
}

// wait notes a connection, so that Close can end it. It reports false after Close.
func (s *sharedListener) wait(conn net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiting == nil {
		return false
	}
	s.waiting[conn] = true
	return true
}

// pass hands something to Accept. It reports false after Close.
func (s *sharedListener) pass(a accepted) bool {
	select {
	case s.ready <- a:
		return true
	case <-s.closed:
		return false
	}
}

func (s *sharedListener) Accept() (net.Conn, error) {
	select {
	case a := <-s.ready:
		return a.conn, a.err
	case <-s.closed:
		return nil, net.ErrClosed
	}
}

func (s *sharedListener) Close() error {
	s.mu.Lock()
	waiting := s.waiting
	s.waiting = nil
	if waiting != nil {
		close(s.closed)
	}
	for conn := range waiting {
		_ = conn.Close()
	}
	s.mu.Unlock()
	return s.Listener.Close()
}

// startedConn gives back the first byte that sort took.
type startedConn struct {
	net.Conn
	first []byte
}

func (c *startedConn) Read(p []byte) (int, error) {
	if len(c.first) > 0 && len(p) > 0 {
		n := copy(p, c.first)
		c.first = c.first[n:]
		return n, nil
	}
	return c.Conn.Read(p)
}

// ReadFrom keeps the fast way in which the system sends files, such as songs to receivers.
func (c *startedConn) ReadFrom(r io.Reader) (int64, error) { return io.Copy(c.Conn, r) }
