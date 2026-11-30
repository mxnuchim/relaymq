package queue

import "time"

// Clock is the queue's only source of time.
//
// Go concept — interfaces are implicit: an interface lists method signatures,
// and ANY type with those methods satisfies it automatically. There is no
// `implements` keyword and no declaration linking the two. So the test's
// fakeClock satisfies Clock simply by having a Now() method — the queue package
// does not know the fake exists, and the test does not have to register it.
// (In TypeScript terms: structural typing, like an interface satisfied by shape
// rather than a nominal `class X implements Y`.)
//
// Why this exists: queue logic must never call time.Now() directly. Lease
// expiry is a function of time, and a test that cannot control time can only
// test it by sleeping — which is slow and flaky. Injecting the clock makes
// "the lease expired 31 seconds later" an instant, deterministic assertion.
type Clock interface {
	Now() time.Time
}

// systemClock is the real clock, and the default when Config.Clock is nil.
//
// Go concept — the empty struct: struct{} occupies zero bytes. It is the
// idiomatic way to say "this type has no data, it exists only to carry
// methods". Note the receiver is a value, not a pointer, since there is
// nothing to mutate.
type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }
