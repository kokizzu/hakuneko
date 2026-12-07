package domain

import (
	"testing"
	"time"
)

func TestTitleLockSetSeparatesTitlesAndSerializesSameTitle(t *testing.T) {
	var locks keyedLockSet
	unlockActive := locks.acquire(titleOperationKey("Fixture", "alpha"), false)
	defer unlockActive()

	otherTitleAcquired := make(chan struct{})
	go func() {
		unlock := locks.acquire(titleOperationKey("fixture", "beta"), true)
		close(otherTitleAcquired)
		unlock()
	}()
	select {
	case <-otherTitleAcquired:
	case <-time.After(time.Second):
		t.Fatal("a lock for another title waited behind the active title")
	}

	sameTitleAttempted := make(chan struct{})
	sameTitleAcquired := make(chan struct{})
	go func() {
		close(sameTitleAttempted)
		unlock := locks.acquire(titleOperationKey("FIXTURE", "alpha"), true)
		close(sameTitleAcquired)
		unlock()
	}()
	<-sameTitleAttempted
	select {
	case <-sameTitleAcquired:
		t.Fatal("an exclusive lock for the active title was not blocked")
	case <-time.After(50 * time.Millisecond):
	}

	unlockActive()
	select {
	case <-sameTitleAcquired:
	case <-time.After(time.Second):
		t.Fatal("same-title exclusive lock did not resume after the active download released")
	}
}
