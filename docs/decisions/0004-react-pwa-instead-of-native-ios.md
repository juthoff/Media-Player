# 0004. Ship a React PWA instead of a native iOS app

## Status

Accepted, 2026-08-14. Taken during planning and first recorded in the project
README; transcribed here in full.

## Context

The library is watched on iPhones and iPads, which argues for a native SwiftUI
app: the best player integration, background audio, offline downloads, a home
screen icon that behaves like an app.

The cost of getting one onto a device is the problem. A native app needs Xcode
and a Mac to build, and an Apple Developer account to distribute. Without the
paid account, a sideloaded build is signed with a free provisioning profile that
expires after seven days — re-signing and reinstalling every week, on every
device, forever, for a household media player. The paid account removes the
weekly chore at an annual cost, and still leaves Xcode as a hard build
dependency.

A browser-based client has none of that. It also runs on the iPad, on a Mac, and
on Android at no extra cost, and the library is already encoded for direct play
in Safari (see [0005](0005-direct-play-only.md)), so `<video>` is sufficient.

## Decision

The client is a React PWA, served by the Go server and embedded into its binary
with `go:embed`. A native iOS client is explicitly kept as a future option, not
a plan.

## Alternatives considered and rejected

- **A native SwiftUI app now.** Weekly re-signing without a developer account,
  or an annual fee with one; plus Xcode as a build requirement and a second
  client to maintain from day one. Deferred rather than dismissed — see the
  consequences below.
- **A hybrid wrapper (Capacitor, Tauri).** Reintroduces the signing and
  distribution problem it is supposed to solve, and adds a framework between the
  player and the browser's media stack.
- **No client at all — point a browser at a directory listing.** Rejected: no
  resume, no library browsing, no episode ordering, which is most of the value.

## Consequences

- **iOS pauses web media when the screen locks**, so background playback is not
  possible. This matters for music, not for watching a film; it is accepted, not
  worked around.
- **Offline downloads are out of reach.** Combined with
  [0006](0006-lan-only-plain-http.md), which rules out a Service Worker, the
  client is online-only by design.
- The PWA reaches the server only through the generated API client in
  `packages/api-client/`, never with hand-written fetch calls.
- The web bundle is embedded in the Go binary, so the add-on is a single
  artifact containing both server and UI.
- The decision is reversible. The API is client-agnostic and Apple ships an
  official OpenAPI generator, so a future SwiftUI client is new UI work rather
  than a rewrite. `ios/` exists as the placeholder for it.
