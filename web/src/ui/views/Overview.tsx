// Overview: every queue at a glance. (The topology flow view lands in m6.3.)
import { shallowArrayEqual, useStore } from "../live";
import { queueNames } from "../../data/selectors";
import { QueueCard } from "./QueueCard";

export function Overview() {
  const names = useStore(queueNames, shallowArrayEqual);
  return (
    <div style={{ padding: 24, display: "grid", gap: 16, gridTemplateColumns: "repeat(auto-fill, minmax(300px, 1fr))" }}>
      {names.map((n) => (
        <QueueCard key={n} name={n} />
      ))}
    </div>
  );
}
