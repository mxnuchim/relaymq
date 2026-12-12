// Everything in one script: starts its own broker, queues 20 jobs, works
// through them with a worker that sometimes fails, and reports what happened.
//
//   npm run demo           runs and exits
//   npm run demo -- --ui   keeps the broker up afterwards, to look around the UI
import { startBroker } from "relaymq/broker";

const keep = process.argv.includes("--ui");
const broker = await startBroker({ port: keep ? 7070 : 0 });
const mq = broker.client;
console.log(`broker running at ${broker.url}`);

await mq.createQueue("jobs", { maxAttempts: 3, backoffBaseMs: 200 });
for (let i = 1; i <= 20; i++) await mq.publish("jobs", { n: i });

let failures = 0;
const worker = mq.consume<{ n: number }>(
  "jobs",
  async (job) => {
    await new Promise((r) => setTimeout(r, 50));
    if (job.body.n % 7 === 0) throw new Error(`job ${job.body.n} always fails`);
    if (job.attempt === 1 && job.body.n % 3 === 0) throw new Error(`job ${job.body.n} fails once`);
  },
  { concurrency: 4, consumer: "demo-worker", onError: () => failures++ },
);

// Wait until every job is either done or dead.
for (;;) {
  const { stats } = await mq.queue("jobs");
  if (stats.acked + stats.dead === 20) break;
  await new Promise((r) => setTimeout(r, 100));
}
await worker.stop();

const { stats } = await mq.queue("jobs");
const dead = await mq.deadLetters<{ n: number }>("jobs", { includeBodies: true });
console.log(`done: ${stats.acked} acked, ${stats.dead} dead, ${failures} failed attempts along the way`);
console.log(`dead letters: ${dead.messages.map((m) => `job ${m.body?.n} (${m.attempts} attempts, ${m.cause})`).join(", ")}`);

if (keep) {
  console.log(`\nOpen ${broker.url} to see the queue. Ctrl-C to stop.`);
  process.on("SIGINT", () => void broker.stop().then(() => process.exit(0)));
} else {
  await broker.stop();
}
