package outbox

import "testing"

// A chain is busy while a write on it runs or waits on a hold, and idle once
// it has drained.
func TestSaveQueueBusyWhileAWriteIsOnTheChain(t *testing.T) {
	q := NewSaveQueue()
	if q.Busy("t") {
		t.Fatal("an empty chain is busy")
	}
	running, release := make(chan struct{}), make(chan struct{})
	q.Enqueue("t", func() bool { close(running); <-release; return true })
	<-running
	if !q.Busy("t") || q.Busy("u") {
		t.Fatal("the running write's chain is not busy, or another key is")
	}
	close(release)
	done := make(chan struct{})
	q.After("t", func(bool) { close(done) })
	<-done
	for q.Busy("t") {
	}
	unhold := q.Hold("h")
	q.EnqueueAfterHolds("h", func() bool { return true })
	if !q.Busy("h") {
		t.Fatal("a write waiting on a hold is not busy")
	}
	unhold()
}
