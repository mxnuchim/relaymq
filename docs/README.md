# RelayMQ documentation

| Document | What's in it |
|---|---|
| **[CONCEPTS.md](CONCEPTS.md)** | The whole thing from first principles, no assumed knowledge. What a message queue is, what a lease is, why a late ack must be refused, threads and concurrency and channels and the actor pattern, long polling, why there is an HTTP API at all, and how to run and deploy the binary. |
| **[ARCHITECTURE.md](ARCHITECTURE.md)** | What the code is and where. The four layers, the file map, the real code from each layer, and one request traced end to end. |
| **[DECISIONS.md](DECISIONS.md)** | Every design decision, why it was made, and what it cost. |
| **[ROADMAP.md](ROADMAP.md)** | Where the project is, what is deliberately missing, and the next four steps with design sketches. Start here in a new session. |

Start with CONCEPTS if you want to understand the ideas, ARCHITECTURE if you want
to find your way around the code, ROADMAP if you are picking up the work.

The diagrams live in [`diagrams/`](diagrams) as plain SVG — no build step, and
they render on GitHub and in any Markdown previewer.
