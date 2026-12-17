# Waydisplay

A low-latency remote-display prototype: a static browser client, Cloudflare Worker + Durable Objects signaling, and a Windows host written in Go.

## Project status

This repository contains the first reproducible foundation. The browser UI and room/signaling service are implemented; the Go host is an integration scaffold, not yet a production-ready streaming host. Hardware capture, H.264 packetization, input injection hardening, TURN deployment, and end-to-end testing still need to be completed.

## Architecture

- **web/** — responsive static client. A viewer enters a room ID and six-digit PIN, then negotiates WebRTC with the host.
- **worker/** — Cloudflare Worker API and Durable Object room. Room credentials are generated server-side; WebSocket signaling is relayed between the host and viewer.
- **host/** — Go Windows host scaffold using Pion WebRTC and Gorilla WebSocket. It starts a room and connects to signaling.

## Run the signaling service locally

Requirements: Node.js 20+ and npm.

```sh
cd worker
npm install
npm run dev
```

Wrangler serves the static client from `web/` and the Worker API on the same origin. For local development, use the URL printed by Wrangler.

## Deploy to Cloudflare

1. Create a Cloudflare Workers project and authenticate with `npx wrangler login`.
2. Review `worker/wrangler.jsonc` and set your account-specific deployment configuration if needed.
3. From `worker/`, run `npm install` then `npm run deploy`.
4. Configure the deployed Worker URL in the host's `config.json`.

The Durable Object SQLite migration is declared in `worker/wrangler.jsonc`.

## Build the host

Requirements: Go 1.24+ and a Windows machine for actual desktop capture/input integration.

```sh
cd host
go mod tidy
go build -o waydisplay-host.exe .
```

Copy `config.example.json` to `config.json` and set `worker_url`. The current host creates a room and establishes its authenticated signaling connection. The capture/input pipeline is deliberately marked as incomplete; do not expose this prototype to untrusted networks.

## Security notes

- Room PINs and host tokens are generated with a cryptographically secure random source.
- The Worker stores only a SHA-256 digest of the viewer PIN and host token.
- WebSocket connections must present a room-scoped token.
- Use HTTPS/WSS in production.
- This prototype does not yet include a TURN server, rate limiting, account management, audit logging, or a hardened input-permission model. Do not use it as a security boundary.

## Next milestones

1. Complete host H.264 capture using FFmpeg (ddagrab/NVENC where available, with a safe fallback).
2. Implement bounded Annex-B parsing and Pion video track forwarding.
3. Add explicit viewer consent and restricted SendInput handling.
4. Add TURN configuration, reconnect logic, adaptive bitrate/FPS, and browser/device testing.
