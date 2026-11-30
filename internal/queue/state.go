package queue

// State is the lifecycle state of a single message.
//
// Go concept — no real enums: Go has no enum type that carries data, so the
// convention is a small integer type plus a block of constants. The compiler
// will not stop you writing State(99), which is exactly why CLAUDE.md and
// LEARNINGS 2026-10-27 insist that state changes go only through the Queue
// methods, each of which checks the current state first.
type State uint8

// The message lifecycle. Delayed was appended rather than inserted, so the
// existing values kept their numbers.
//
// Go concept — iota: inside a const block, iota counts 0, 1, 2, ... down the
// lines, so each name after the first repeats the expression implicitly.
// Starting at `iota + 1` deliberately leaves 0 unused, which means the zero
// value of State is NOT a valid state. That matters because Go zero-values
// every struct field it does not initialise: if a message is ever created
// without setting .state, it reads as 0 and String() reports "invalid" instead
// of silently pretending to be Ready.
const (
	StateReady   State = iota + 1 // waiting in the queue to be delivered
	StateLeased                   // lent to a consumer, waiting for an ack
	StateAcked                    // done; terminal
	StateDead                     // out of attempts; terminal (dead-lettered)
	StateDelayed                  // waiting for a timer: a publish delay or a retry backoff
)

// String makes State printable, so failed assertions say "leased" not "2".
func (s State) String() string {
	switch s {
	case StateReady:
		return "ready"
	case StateLeased:
		return "leased"
	case StateAcked:
		return "acked"
	case StateDead:
		return "dead"
	case StateDelayed:
		return "delayed"
	default:
		return "invalid"
	}
}
