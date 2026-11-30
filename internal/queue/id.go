package queue

import "strconv"

// MessageID identifies one message inside one queue.
//
// Go concept — named types: `type MessageID uint64` creates a brand new type
// that happens to be stored as a uint64. It is NOT an alias. A plain uint64
// will not compile where a MessageID is expected without an explicit
// conversion, so you cannot accidentally pass an attempt count where an ID
// belongs. TypeScript's closest equivalent is a branded type
// (`type MessageID = number & { __brand: 'MessageID' }`), except in Go you get
// it for free and the compiler enforces it everywhere.
//
// IDs are a per-queue sequence starting at 1, so they are unique within a queue
// and sort in publish order — which is exactly what "take the oldest Ready
// message" and "order this message's event timeline" need, with no extra field.
// Zero is never a valid ID; it is the zero value, which means "unset".
//
// Scope note: these are per-queue sequence numbers, like Kafka's per-partition
// offsets. When M2 introduces multiple queues, a message is identified by the
// pair (queue name, MessageID) rather than by the ID alone.
type MessageID uint64

// String makes MessageID satisfy fmt.Stringer, so %s and %v print "7" instead
// of a raw number, and test failures read clearly.
//
// Go concept — methods on non-struct types: Go lets you hang methods on any
// type you declared yourself, not just structs. The receiver `(id MessageID)`
// is a value copy, which is what you want for a number.
func (id MessageID) String() string {
	return strconv.FormatUint(uint64(id), 10)
}
