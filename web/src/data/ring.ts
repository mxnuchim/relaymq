/**
 * A fixed-capacity ring buffer. Pushing past capacity overwrites the oldest
 * item, so memory stays flat however long the tab runs.
 *
 * It is mutable on purpose and lives outside the reducer's state: it is a
 * log, read by the event inspector, and copying 10,000 entries per frame to
 * keep it immutable would cost more than everything else combined.
 */
export class Ring<T> {
  private items: (T | undefined)[];
  private head = 0; // next write position
  private count = 0;
  /** Bumps on every push, so readers can tell when to re-read. */
  version = 0;

  constructor(readonly capacity: number) {
    if (capacity < 1) throw new Error("ring capacity must be at least 1");
    this.items = new Array(capacity);
  }

  get size(): number {
    return this.count;
  }

  push(item: T): void {
    this.items[this.head] = item;
    this.head = (this.head + 1) % this.capacity;
    if (this.count < this.capacity) this.count++;
    this.version++;
  }

  /** Oldest first. */
  toArray(): T[] {
    const out: T[] = [];
    const start = (this.head - this.count + this.capacity) % this.capacity;
    for (let i = 0; i < this.count; i++) out.push(this.items[(start + i) % this.capacity] as T);
    return out;
  }

  clear(): void {
    this.items = new Array(this.capacity);
    this.head = 0;
    this.count = 0;
    this.version++;
  }
}
