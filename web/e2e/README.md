# Browser playback check

One end-to-end test: the development container plays a title in a real browser (#902).

## Purpose

`src/` is tested under jsdom, which has no media pipeline: those tests assert on the markup a
`<video>` is given, never on it playing. This directory holds the one test that does watch it play.
It drives Google Chrome through Playwright against the container `deploy/docker-compose.yml` starts,
and so scripts the walkthrough in
[`deploy/README.md`](../../deploy/README.md#playing-a-title-from-a-browser).

## Mechanics

[`tools/playback-check.sh`](../../tools/playback-check.sh) (`make test-playback`, and the CI
`playback` job) does the following:
- builds the development image
- generates a ten-second H.264/AAC clip, `Playback Check (2026).mp4`, with that image's own ffmpeg
- starts the container under its own compose project with a fresh admin token
- runs `npm -w web run test:playback`
- removes the container and its volume afterwards

[`playback.e2e.ts`](playback.e2e.ts) then performs these steps:
1. polls `getScanStatus` until the startup scan (`scan.onStartup`) completes
2. issues a pairing with the admin token and claims it through the web client's own `claimPairing`
3. finds the clip in `listMovies`
4. stores the device token under `DEVICE_TOKEN_KEY` and opens `#/play/movie/<id>`
5. waits until the `<video>` element's `currentTime` reaches one second

[`../vitest.e2e.config.ts`](../vitest.e2e.config.ts) runs only `e2e/**/*.e2e.ts`, in Node. The
default `vitest run` never matches a `.e2e.ts` file, so `make test` needs neither Docker nor a
browser.

Running it locally needs Docker and an installed Google Chrome. If Chrome is missing,
`npx playwright install chrome` installs it. Port `127.0.0.1:8080` must be free, because the check
uses the same compose file as local development.

## Design

**Chrome, not Playwright's bundled Chromium.** The server direct-plays only H.264 with AAC
(`server/internal/media/verdict.go`, ADR 0005), and the bundled Chromium has neither decoder. So
`currentTime` would never move, whatever the server did. `ubuntu-24.04` runners ship Chrome, so CI
downloads no browser. The `playwright` package is the browser dependency #647 shares.

**The contract's types, not a second client.** The claim goes through `createApiClient`. The
admin and list routes, which the web client does not offer, are typed `satisfies keyof paths`, the
same way `client.ts` types its own routes. A contract rename therefore fails `tsc` here too.

**Nothing secret is printed.** Failures name a path and a status, never the admin token, the
device token or a stream URL.
