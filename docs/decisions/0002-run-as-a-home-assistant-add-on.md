# 0002. Run as a Home Assistant add-on on a Raspberry Pi 4

## Status

Accepted, 2026-08-14. Taken during planning and first recorded in the project
README; transcribed here in full. Follows from
[0001](0001-server-does-not-run-on-the-nas.md).

## Context

With the NAS ruled out, the server needs a host. The household already runs a
Raspberry Pi 4 with Home Assistant OS — an always-on, low-power machine on the
same LAN as both the NAS and the clients. Adding a second always-on device to
run one service would be hard to justify next to it.

HAOS is not a general-purpose Linux host. It is an appliance OS with a
supervisor that manages what runs on it, and it deliberately restricts arbitrary
containers: starting one outside the supervisor marks the installation
*unsupported*, which changes what the Home Assistant project will help with and
risks the automation setup the household actually depends on. The sanctioned
mechanism for running additional software is a custom add-on — a container the
supervisor knows about, built from a repository the user adds.

## Decision

The server ships as a Home Assistant add-on and runs on the existing Raspberry
Pi 4. The library roots are mounted through HAOS network storage, one mount per
configured root.

## Alternatives considered and rejected

- **A bare Docker container on the Pi.** Would mark the HAOS installation
  unsupported. The Pi's primary job is home automation; a media server is not
  worth putting that in a state the upstream project disclaims.
- **A second machine — a spare Pi, a mini PC, an old laptop.** Another device to
  power, patch and remember. The existing Pi is idle enough to absorb a service
  whose steady-state load is close to zero.
- **Reinstalling the Pi as plain Linux with Home Assistant in a container.**
  Rebuilds a working automation setup to accommodate a side project, and moves
  the supervisor's maintenance burden onto the household.

## Consequences

- Deployment is add-on packaging: a `config.yaml` and a Dockerfile under
  `deploy/addon/`, installed from a repository rather than pulled by hand.
- The binary must be `linux/arm64`. This is the constraint that drives
  [0003](0003-write-the-server-in-go.md), and `make build-linux-arm64` exists to
  keep it verifiable on any developer machine.
- Configuration flows through the add-on options schema, and the library roots
  are declared as HAOS network-storage mounts rather than arbitrary paths.
- Derived data — the SQLite index and generated thumbnails — is written to the
  Pi's SSD, because the NAS mount is read-only.
- The Pi's single gigabit NIC is the throughput ceiling for the whole system.
