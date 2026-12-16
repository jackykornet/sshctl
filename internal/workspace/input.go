package workspace

import (
	"io"
	"sync"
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

// fill queues everything read from src until src fails or the queue closes.
func (q *inputQueue) fill(src io.Reader) {
	defer q.close()
	b := make([]byte, 32*1024)
	for {
		n, err := src.Read(b)
		if n > 0 && !q.push(b[:n]) {
			return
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
