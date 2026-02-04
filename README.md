# TorPulse (WIP)

TorPulse is a simple, lightweight, self-hosted monitoring tool for Tor relays (exit and non-exit)

It is designed for relay operators who want a simple “single-page” overview of their relays, without storing historical data on disk and without running a heavy monitoring stack.

Project in early development.

## Why TorPulse?

A defined use case : I want a dead simple, reliable, and light dashboard for relays I operate without the complex setup needed for DB monitoring systems and the risks that come with it. No ports to open on the relays, no commands received (on their side ofc).

*Think of it like having a glance at nyx, but remotely, all relays at once, without keeping data.*

- easy to deploy (Docker for the portal; a single Go binary for the agent)
- minimal attack surface (agent pushes metrics; portal never connects back)
- privacy-first by design (no metrics history on disk; only short RAM buffers)
- simple UX: 2 main charts + a relay list (Nyx-like high level view, but centralized)

## What it does (current)

TorPulse has two components:

1) Portal (Python)
- A stateless web portal (as much as possible)
- Keeps only the latest state per relay + a short time window in RAM (up to 7 days, 1-minute buckets)
- Exposes a single web page:
  - Chart 1: aggregated bandwidth usage (stacked by relay)
  - Chart 2: Tor connections (stacked by relay)
  - Below: relay list (table or cards) with live stats and “last seen”

2) Agent (Go)
- Runs on each relay server
- Collects only essential information and pushes it to the portal over HTTP(S)
- No remote commands, no “pull”, no tunnel

## Data sources (Tor)

The agent reads Tor data locally on the relay:

- Tor MetricsPort (`/metrics`) for current connection gauges:
  - e.g. `tor_relay_connections{type="OR", state="opened", ...}`
- Tor ControlPort/ControlSocket (Nyx-style) for:
  - relay fingerprint (optionall)
  - Tor version, uptime
  - traffic totals (`traffic/read`, `traffic/written`) to compute bandwidth

Important: MetricsPort and ControlPort/Socket must **NOT** be exposed publicly.
They should be bound to localhost / unix socket only.

## Security model (simple on purpose)

- The agent only pushes data to the portal (one-way **only**).
- Authentication is done with a token.
- The portal stores no metrics on disk (RAM only). A restart wipes the monitoring data.
- Only technical config (tokens, container config, reverse proxy TLS, etc.) is expected to be persisted.

This is intentionally simple. More advanced auth (mTLS) may be added later.

## What TorPulse does NOT do

- No long-term historical database
- No alerting (yet)
- No deep per-connection drill-down (Nyx is the best for that locally)
- No log collection (future ideas may include counters only, but never raw logs)

## Quick overview of the UI

The main page is built to be “operator friendly”:

- Bandwidth chart (stacked by relay) for the available time window (up to 7 days)
- Connections chart (stacked by relay)
- Relay list showing:
  - name / id
  - current bandwidth
  - total bytes since Tor start
  - current Tor opened connections
  - uptime, Tor version
  - last seen

The time window auto-adapts to the available data:
if the portal only has 1 hour of data, the chart displays only that 1 hour (full width).

## Deployment goals

The portal is designed to be easy to deploy on:
- NAS (Unraid)
- VPS
- on-prem servers

Typical setup:
- Portal in Docker
- Reverse proxy handles TLS (optional but recommended)
- Agents run as a system service (systemd) on each relay machine

## Project status

TorPulse is currently a WIP prototype:
- core portal + core charts are working
- basic agent works against real Tor relays
- packaging, documentation and hardening are still in progress

## Roadmap (overview / high level)

- clean install docs (portal + agent)
- safer token management (per-relay tokens by default)
- better UI controls (MB/Mbits, sorting, light mode)
- optional enrichments (public relay flags via Onionoo, version recommendations)
- optional lightweight alerting (offline relay detection)


## License

To be defined
