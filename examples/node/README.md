# Using RelayMQ from a TypeScript project

The scripts are TypeScript, run directly by Node 22.18+ (no build step).

```sh
npm install
```

## Everything in one go

```sh
npm run demo          # starts a throwaway broker, runs 20 jobs, prints what happened
npm run demo -- --ui  # same, then keeps the broker up: open http://localhost:7070
```

## A broker, a worker and a producer

Three terminals, the way you would run it for real:

```sh
npm run broker            # 1. the broker and its UI on http://localhost:7070
npm run worker            # 2. sends "emails" as they arrive; ~1 in 5 fails and is retried
npm run producer -- 50    # 3. queues 50 emails
```

Open http://localhost:7070 and watch them flow. Stop the worker with Ctrl-C:
it finishes the emails in hand first. Run the producer again with the worker
stopped, and the emails wait in the queue until a worker comes back.

## Trying a build that is not on npm yet

From the repository root:

```sh
node npm/scripts/build.mjs --host      # builds and packs relaymq for this machine
cd examples/node
v=$(node -p 'require("../../npm/relaymq/package.json").version')
npm install ../../npm/dist/tarballs/relaymq-$v.tgz ../../npm/dist/tarballs/relaymq-$(node -p 'process.platform+"-"+process.arch')-$v.tgz
```

`node npm/scripts/smoke.mjs` does all of that in a scratch directory and checks every script here works.
