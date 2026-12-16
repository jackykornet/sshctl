package workspace

import (
	"io"
	"sync"

	"github.com/charmbracelet/x/ansi"
)

// maxQueuedInput is how much input a Session holds for a program that is not
// reading it. Past it, new input is dropped.
const maxQueuedInput = 4 << 20

// inputQueue carries what the emulator sends to a Session's program (keys,
// mouse events, pastes and replies to terminal queries). fill reads the
// emulator's input pipe promptly, so writes into the emulator always
// complete, and drain writes the queue to the pseudo-terminal as fast as the
// program reads it. The queue is bounded and belongs to one runner: what is
// left in it when the runner closes is discarded.
type inputQueue struct {
	mu     sync.Mutex
	cond   *sync.Cond
	buf    []byte
	closed bool
}

func newInputQueue() *inputQueue {
	q := &inputQueue{}
	q.cond = sync.NewCond(&q.mu)
	return q
}

// fill queues what is read from src until src fails or the queue closes.
// Each write into the emulator (a key, a mouse event, a reply) is queued
// whole or dropped whole, and so is a bracketed paste, which vt writes as
// three: its start, its text and its end. src is the emulator's io.Pipe,
// which never returns two writes in one read but splits a write longer than
// the buffer over several, so the rule is: a read that fills the buffer
// continues into the next one, and a read that does not ends the write,
// unless a paste's start has been read and its end not yet. A write whose
// length is a multiple of the buffer therefore waits for the next one, and
// both are queued or dropped together.
func (q *inputQueue) fill(src io.Reader) {
	defer q.close()
	b := make([]byte, 32*1024)
	var write []byte // the write being read
	tooBig, paste := false, false
	for {
		n, err := src.Read(b)
		if n > 0 {
			piece := b[:n]
			switch string(piece) {
			case ansi.BracketedPasteStart:
				paste = true
			case ansi.BracketedPasteEnd:
				paste = false
			}
			if !tooBig && len(write)+n > maxQueuedInput {
				tooBig, write = true, nil
			}
			if !tooBig {
				write = append(write, piece...)
			}
			if n < len(b) && !paste {
				if !tooBig && !q.push(write) {
					return
				}
				write, tooBig = nil, false
			}
		}
		if err != nil {
			return
		}
	}
}

// push queues p whole, or drops it when the queue would pass its limit. It
// reports false once the queue is closed.
func (q *inputQueue) push(p []byte) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	if len(q.buf)+len(p) <= maxQueuedInput {
		q.buf = append(q.buf, p...)
		q.cond.Signal()
	}
	return true
}

// drain writes queued input to dst until a write fails or the queue closes.
// It writes in chunks, so input held by a blocked write counts once.
func (q *inputQueue) drain(dst io.Writer) {
	chunk := make([]byte, 32*1024)
	for {
		q.mu.Lock()
		for len(q.buf) == 0 && !q.closed {
			q.cond.Wait()
		}
		if q.closed {
			q.mu.Unlock()
			return
		}
		n := copy(chunk, q.buf)
		q.buf = q.buf[n:]
		q.mu.Unlock()
		if _, err := dst.Write(chunk[:n]); err != nil {
			q.close()
			return
		}
	}
}

// close stops fill and drain and discards queued input.
func (q *inputQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.buf = nil
	q.cond.Broadcast()
	q.mu.Unlock()
}
