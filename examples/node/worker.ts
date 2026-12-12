// A worker: sends "emails" from the queue. About one in five fails, to show
// retries and dead letters. Run it while `npm run broker` is running, then
// `npm run producer`, and watch http://localhost:7070.
import { RelayMQ, type Job } from "relaymq";

interface Email {
  to: string;
  template: string;
}

const mq = new RelayMQ();

async function sendEmail(job: Job<Email>): Promise<void> {
  await new Promise((r) => setTimeout(r, 200 + Math.random() * 800)); // the "work"
  if (Math.random() < 0.2) throw new Error("the mail server said no");
  console.log(`sent ${job.body.template} to ${job.body.to} (attempt ${job.attempt})`);
}

const worker = mq.consume<Email>("emails", sendEmail, {
  concurrency: 2,
  consumer: "mailer-1",
  onError: (err) => console.warn(`! ${err.message}`),
});
console.log(`worker ${worker.id} is waiting for emails on ${mq.url}. Ctrl-C to stop.`);

process.on("SIGINT", async () => {
  console.log("\nfinishing the jobs in hand…");
  await worker.stop();
  process.exit(0);
});
