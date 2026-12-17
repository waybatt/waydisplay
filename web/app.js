const $ = (selector) => document.querySelector(selector);
const form = $("#join-form");
const message = $("#message");
const button = $("#join-button");
const viewer = $("#viewer");
const video = $("#remote-video");
let socket;
let peer;
let gamepadChannel;
let active = false;
let gamepadFrame = 0;
let lastGamepadSend = 0;
let lastGamepadPayload = "";

function showError(text) { message.textContent = text; }
function signal(data) {
  if (!socket || socket.readyState !== WebSocket.OPEN) throw new Error("Sinyal bağlantısı hazır değil.");
  socket.send(JSON.stringify(data));
}

form.addEventListener("submit", async (event) => {
  event.preventDefault();
  if (active) return;
  const room = $("#room").value.trim().toLowerCase();
  const pin = $("#pin").value.trim();
  if (!/^[a-f0-9]{16}$/.test(room) || !/^\d{6}$/.test(pin)) {
    showError("Room ID 16 karakter, PIN ise 6 rakam olmalı.");
    return;
  }
  button.disabled = true;
  showError("");
  try {
    const response = await fetch(`/api/rooms/${room}/join`, {
      method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ pin })
    });
    if (!response.ok) throw new Error("Oda bulunamadı veya PIN hatalı.");
    const { viewer_token } = await response.json();
    await connect(room, viewer_token);
  } catch (error) {
    showError(error.message || "Bağlantı kurulamadı.");
    button.disabled = false;
  }
});

async function connect(room, token) {
  const scheme = location.protocol === "https:" ? "wss:" : "ws:";
  socket = new WebSocket(`${scheme}//${location.host}/signal/${room}?role=viewer&token=${encodeURIComponent(token)}`);
  socket.addEventListener("open", () => {
    active = true;
    viewer.classList.remove("hidden");
    $("#connection-state").textContent = "Host bekleniyor…";
  });
  socket.addEventListener("message", async ({ data }) => {
    let packet;
    try { packet = JSON.parse(data); } catch { return; }
    try {
      if (packet.type === "offer") {
        peer = new RTCPeerConnection({ iceServers: [{ urls: "stun:stun.l.google.com:19302" }] });
        // Gamepad input travels directly over an unreliable, unordered WebRTC data channel.
        gamepadChannel = peer.createDataChannel("waydisplay-gamepad", {
          ordered: false,
          maxRetransmits: 0
        });
        gamepadChannel.addEventListener("open", startGamepadPolling);
        gamepadChannel.addEventListener("close", stopGamepadPolling);
        peer.ontrack = ({ streams }) => { video.srcObject = streams[0]; $("#connection-state").textContent = "Bağlandı"; };
        peer.onconnectionstatechange = () => {
          $("#connection-state").textContent = peer.connectionState === "connected" ? "Bağlandı" : peer.connectionState;
          if (peer.connectionState === "failed" || peer.connectionState === "closed") stopGamepadPolling();
        };
        await peer.setRemoteDescription(packet);
        const answer = await peer.createAnswer();
        await peer.setLocalDescription(answer);
        if (peer.iceGatheringState !== "complete") {
          await new Promise((resolve) => {
            peer.addEventListener("icegatheringstatechange", () => {
              if (peer.iceGatheringState === "complete") resolve();
            });
          });
        }
        signal({ type: "answer", sdp: peer.localDescription.sdp });
      } else if (packet.type === "candidate" && peer) {
        await peer.addIceCandidate(packet.candidate);
      }
    } catch (error) { $("#connection-state").textContent = "Bağlantı hatası"; console.error(error); }
  });
  socket.addEventListener("close", () => { stopGamepadPolling(); $("#connection-state").textContent = "Sinyal bağlantısı kesildi"; });
  socket.addEventListener("error", () => { showError("Sinyal sunucusuna ulaşılamadı."); });
}

function startGamepadPolling() {
  stopGamepadPolling();
  lastGamepadPayload = "";
  const poll = (timestamp) => {
    if (!active || !gamepadChannel || gamepadChannel.readyState !== "open") return;
    if (timestamp - lastGamepadSend >= 16) {
      const pads = navigator.getGamepads ? navigator.getGamepads() : [];
      const pad = Array.from(pads).find((item) => item && item.connected);
      if (pad) {
        const state = {
          type: "gamepad",
          index: pad.index,
          id: String(pad.id).slice(0, 120),
          mapping: pad.mapping,
          axes: Array.from(pad.axes).slice(0, 8).map((v) => clamp(v, -1, 1)),
          buttons: Array.from(pad.buttons).slice(0, 32).map((b) => ({
            pressed: !!b.pressed,
            value: clamp(b.value, 0, 1)
          }))
        };
        const payload = JSON.stringify(state);
        if (payload !== lastGamepadPayload && gamepadChannel.bufferedAmount < 16384) {
          gamepadChannel.send(payload);
          lastGamepadPayload = payload;
        }
      } else if (lastGamepadPayload !== "disconnected" && gamepadChannel.bufferedAmount < 16384) {
        gamepadChannel.send(JSON.stringify({ type: "gamepad", connected: false, axes: [], buttons: [] }));
        lastGamepadPayload = "disconnected";
      }
      lastGamepadSend = timestamp;
    }
    gamepadFrame = requestAnimationFrame(poll);
  };
  gamepadFrame = requestAnimationFrame(poll);
}

function clamp(value, min, max) {
  const number = Number(value);
  return Number.isFinite(number) ? Math.max(min, Math.min(max, number)) : 0;
}

function stopGamepadPolling() {
  if (gamepadFrame) cancelAnimationFrame(gamepadFrame);
  gamepadFrame = 0;
  if (gamepadChannel && gamepadChannel.readyState === "open") {
    try { gamepadChannel.send(JSON.stringify({ type: "gamepad", connected: false, axes: [], buttons: [] })); } catch {}
  }
}

function leave() {
  active = false;
  stopGamepadPolling();
  if (peer) peer.close();
  if (socket) socket.close();
  peer = null; socket = null; gamepadChannel = null; video.srcObject = null;
  viewer.classList.add("hidden");
  button.disabled = false;
}
$("#leave-button").addEventListener("click", leave);
window.addEventListener("beforeunload", () => { stopGamepadPolling(); if (socket) socket.close(); });
