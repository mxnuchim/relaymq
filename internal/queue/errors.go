package queue

import "errors"

// Sentinel errors: one per rule a caller can break.
//
// Go concept — errors are values, not exceptions. A function returns an error
// as its last result; nothing is thrown and nothing unwinds the stack. A
// "sentinel" is one pre-made error value, stored in a package-level variable,
// that callers compare against to learn WHICH rule was broken. The standard
// library does the same thing with io.EOF and sql.ErrNoRows.
//
// Callers must compare with errors.Is, never with == and never on the message
// text:
//
//	if errors.Is(err, queue.ErrWrongConsumer) { ... }
//
// Comparing text breaks the moment the wording changes. errors.Is also keeps
// working when the error has been wrapped (see below), which == does not.
//
// Go concept — wrapping with %w: the methods below add context without losing
// identity, e.g. fmt.Errorf("ack %s: %w", id, ErrNotLeased). That prints
// "ack 7: relaymq: message is not leased" AND errors.Is(err, ErrNotLeased)
// still reports true, because %w records a link to the original that errors.Is
// follows. Using %s or %v instead would build an unrelated error and silently
// break every errors.Is check. (TypeScript analogue: `new Error(msg, { cause })`
// plus walking the .cause chain, which is what errors.Is does for you.)
//
// These are the errors M1b's HTTP layer will map to status codes:
// ErrNotFound -> 404, ErrNotLeased -> 409, ErrWrongConsumer -> 409.
var (
	// ErrNotFound means no message with that ID exists in this queue.
	ErrNotFound = errors.New("relaymq: message not found")

	// ErrNotLeased means the message exists but is not currently leased, so
	// there is no lease to ack or nack. It covers a Ready message, an already
	// acked message, a dead-lettered message, and the common real-world case
	// of an ack arriving after the lease expired and the message went back to
	// Ready.
	ErrNotLeased = errors.New("relaymq: message is not leased")

	// ErrWrongConsumer means the message is leased, but to a different
	// consumer. This is the dangerous case the lease model exists to catch: a
	// consumer held a message too long, the lease expired, another consumer
	// picked the message up, and now the first consumer's late ack arrives. It
	// must be refused, or the message the second consumer is still working on
	// would be marked done.
	ErrWrongConsumer = errors.New("relaymq: message is leased by a different consumer")

	// ErrNotDead means a requeue was asked for on a message that is not
	// dead-lettered. Only a dead message can be requeued; a Ready or Leased
	// one is already on its way.
	ErrNotDead = errors.New("relaymq: message is not dead-lettered")
)
