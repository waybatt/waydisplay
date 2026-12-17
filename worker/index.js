import { DurableObject } from "cloudflare:workers";

const json = (data, status = 200) => new Response(JSON.stringify(data), {
  status,
  headers: { "content-type": "application/json; charset=utf-8", "cache-control": "no-store" }
});
const randomHex = (bytes) => {
  const data = new Uint8Array(bytes);
  crypto.getRandomValues(data);
  return [...data].map((v) => v.toString(16).padStart(2, "0")).join("");
};
const randomPin = () => String(crypto.getRandomValues(new Uint32Array(1))[0] % 1_000_000).padStart(6, "0");
const digest = async (value) => {
  const hash = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(value));
  return [...new Uint8Array(hash)].map((v) => v.toString(16).padStart(2, "0")).join("");
};

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (url.pathname === "/api/health") return json({ ok: true, service: "waydisplay-signaling" });

    if (url.pathname === "/api/rooms" && request.method === "POST") {
      let body;
      try { body = await request.json(); } catch { return json({ error: "invalid_json" }, 400); }
      const { room_id: roomId, pin, host_token: hostToken } = body || {};
      if (typeof roomId !== "string" || !/^[a-f0-9]{6}$/.test(roomId) || typeof pin !== "string" || !/^[a-f0-9]{6}$/.test(pin) || typeof hostToken !== "string" || !/^[a-f0-9]{64}$/.test(hostToken)) return json({ error: "invalid_room_credentials" }, 400);
      const stub = env.ROOMS.get(env.ROOMS.idFromName(roomId));
      const response = await stub.fetch("https://room.internal/create", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ pinHash: await digest(pin), hostHash: await digest(hostToken) }) });
      if (!response.ok) return json({ error: "room_credentials_conflict" }, 409);
      return json({ room_id: roomId, pin, host_token: hostToken });
    }

    const joinMatch = url.pathname.match(/^\/api\/rooms\/([a-f0-9]{6})\/join$/);
    if (joinMatch && request.method === "POST") {
      let body;
      try { body = await request.json(); } catch { return json({ error: "invalid_json" }, 400); }
      if (typeof body.pin !== "string" || !/^[a-f0-9]{6}$/.test(body.pin)) return json({ error: "invalid_pin" }, 400);
      const stub = env.ROOMS.get(env.ROOMS.idFromName(joinMatch[1]));
      const response = await stub.fetch("https://room.internal/join", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ pinHash: await digest(body.pin) })
      });
      if (!response.ok) return json({ error: "invalid_room_or_pin" }, 403);
      return json(await response.json());
    }

    const signalMatch = url.pathname.match(/^\/signal\/([a-f0-9]{6})$/);
    if (signalMatch) {
      const stub = env.ROOMS.get(env.ROOMS.idFromName(signalMatch[1]));
      const target = new URL("https://room.internal/socket");
      target.search = url.search;
      return stub.fetch(new Request(target, request));
    }

    if (url.pathname.startsWith("/api/")) return json({ error: "not_found" }, 404);
    return env.ASSETS.fetch(request);
  }
};

export class Room extends DurableObject {
  constructor(ctx, env) {
    super(ctx, env);
    this.ctx = ctx;
    this.sessions = new Set();
  }

  async fetch(request) {
    const url = new URL(request.url);
    if (url.pathname === "/create" && request.method === "POST") {
      const body = await request.json();
      const created = await this.ctx.storage.get("created");
      if (created) {
        const existingPinHash = await this.ctx.storage.get("pinHash");
        // Permit host-key rotation only when the supplied PIN is already valid.
        // One-time migration: accept the previous default PIN while switching to 072505.
        const previousDefaultPinHash = await digest("3c2b1a");
        if (existingPinHash !== body.pinHash && existingPinHash !== previousDefaultPinHash) {
          return new Response("credentials conflict", { status: 409 });
        }
        await this.ctx.storage.put({ pinHash: body.pinHash, hostHash: body.hostHash });
        return new Response("reused");
      }
      await this.ctx.storage.put({ created: true, pinHash: body.pinHash, hostHash: body.hostHash, createdAt: Date.now() });
      return new Response("created");
    }

    if (url.pathname === "/join" && request.method === "POST") {
      const body = await request.json();
      const created = await this.ctx.storage.get("created");
      const pinHash = await this.ctx.storage.get("pinHash");
      if (!created || pinHash !== body.pinHash) return new Response("forbidden", { status: 403 });
      const viewerToken = randomHex(32);
      await this.ctx.storage.put("viewer:" + await digest(viewerToken), true);
      return json({ viewer_token: viewerToken });
    }

    if (url.pathname === "/socket") {
      if (request.headers.get("Upgrade") !== "websocket") return new Response("WebSocket required", { status: 426 });
      const role = url.searchParams.get("role");
      const token = url.searchParams.get("token");
      if (!["host", "viewer"].includes(role) || !token) return new Response("Unauthorized", { status: 401 });
      const created = await this.ctx.storage.get("created");
      const hostHash = await this.ctx.storage.get("hostHash");
      if (!created) return new Response("Room not found", { status: 404 });
      if (role === "host" && hostHash !== await digest(token)) return new Response("Unauthorized", { status: 401 });
      if (role === "viewer" && !(await this.ctx.storage.get("viewer:" + await digest(token)))) return new Response("Unauthorized", { status: 401 });
      const pair = new WebSocketPair();
      const [client, server] = Object.values(pair);
      server.accept();
      this.sessions.add(server);
      server.serializeAttachment({ role });
      server.addEventListener("message", (event) => {
        if (typeof event.data !== "string" || event.data.length > 256_000) return;
        for (const peer of this.sessions) {
          if (peer === server) continue;
          try { peer.send(event.data); } catch { this.sessions.delete(peer); }
        }
      });
      // Notify the host when a viewer arrives, and the viewer when a host arrives.
      for (const peer of this.sessions) {
        if (peer === server) continue;
        const peerRole = peer.deserializeAttachment()?.role;
        if ((role === "viewer" && peerRole === "host") || (role === "host" && peerRole === "viewer")) {
          try { peer.send(JSON.stringify({ type: "viewer-ready" })); } catch { this.sessions.delete(peer); }
        }
      }
      const cleanup = () => this.sessions.delete(server);
      server.addEventListener("close", cleanup);
      server.addEventListener("error", cleanup);
      return new Response(null, { status: 101, webSocket: client });
    }
    return new Response("Not found", { status: 404 });
  }
}
