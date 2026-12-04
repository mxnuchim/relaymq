// @vitest-environment jsdom
// useStore against the app's store, filled from a real recorded stream (a late
// join to two loaded queues).
import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render } from "@testing-library/react";
import { store, useStore } from "./live";
import { loadFixture, replay } from "../data/replay.testutil";

for (const a of replay(loadFixture("late-join")).actions) store.dispatch(a);
store.flush();

function QueueName({ queue }: { queue: string }) {
  const q = useStore((st) => st.queues.get(queue), [queue]);
  return <span data-testid="name">{q ? `${q.name} has ${q.messages.size} tracked` : `no ${queue}`}</span>;
}

afterEach(cleanup);

describe("useStore", () => {
  it("a selector that reads a prop follows the prop to another queue", () => {
    const { getByTestId, rerender } = render(<QueueName queue="load-0" />);
    expect(getByTestId("name").textContent).toMatch(/^load-0 has \d+ tracked$/);
    rerender(<QueueName queue="load-1" />);
    expect(getByTestId("name").textContent, "not the first queue's value, kept from before").toMatch(/^load-1 has \d+ tracked$/);
  });

  it("and to a queue that does not exist", () => {
    const { getByTestId, rerender } = render(<QueueName queue="load-0" />);
    rerender(<QueueName queue="no-such-queue" />);
    expect(getByTestId("name").textContent).toBe("no no-such-queue");
  });
});
