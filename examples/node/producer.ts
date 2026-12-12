// A producer: queues some emails. `npm run producer -- 50` queues 50.
import { RelayMQ } from "relaymq";

const mq = new RelayMQ();
const count = Number(process.argv[2] ?? 10);

for (let i = 1; i <= count; i++) {
  const { id } = await mq.publish("emails", { to: `user${i}@example.com`, template: "welcome" });
  console.log(`queued email #${id} for user${i}@example.com`);
}
const { stats } = await mq.queue("emails");
console.log(`emails: ${stats.ready} ready, ${stats.leased} being sent, ${stats.acked} sent, ${stats.dead} dead`);
