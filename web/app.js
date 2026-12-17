const $ = (selector) => document.querySelector(selector);
const form = $("#join-form");
const message = $("#message");
const button = $("#join-button");
const viewer = $("#viewer");
const video = $("#remote-video");
let socket;
let peer;
let active = false;
let statsTimer = null;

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
  if (!/^[a-f0-9]{6}$/.test(room)) {
    showError("Host kodu 6 karakter olmalı. Örnek: 1a2b3c.");
    return;
  }
  if (!/^\d{6}$/.test(pin)) {
    showError("Şifre 6 rakamdan oluşmalı.");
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
        if (peer) peer.close();
        video.srcObject = null;
        peer = new RTCPeerConnection({ iceServers: [{ urls: "stun:stun.l.google.com:19302" }] });
        peer.ontrack = async (event) => {
          // Keep supported browser playout queues as short as possible.
          try {
            if ("playoutDelayHint" in event.receiver) event.receiver.playoutDelayHint = 0;
            if ("jitterBufferTarget" in event.receiver) event.receiver.jitterBufferTarget = 0;
          } catch {}
          video.srcObject = event.streams[0];
          // Audio is enabled; browsers may require a user gesture before playback.
          video.muted = false;
          video.volume = 1;
          video.playsInline = true;
          try {
            await video.play();
            delete video.dataset.audioNeedsGesture;
          } catch (error) {
            video.dataset.audioNeedsGesture = "1";
            console.warn("Tap the video once to enable audio playback:", error);
          }
          $("#connection-state").textContent = "Bağlandı";
          $("#connection-state").textContent = "Bağlandı";
        };
        peer.onconnectionstatechange = () => {
          $("#connection-state").textContent = peer.connectionState === "connected" ? "Bağlandı" : peer.connectionState;
        };
        startNetworkMonitor(peer);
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
  socket.addEventListener("close", () => { $("#connection-state").textContent = "Sinyal bağlantısı kesildi"; });
  socket.addEventListener("error", () => { showError("Sinyal sunucusuna ulaşılamadı."); });
  setupTouchControls();
  setupGamepadInput();
}

video.addEventListener("pointerdown", async () => {
  if (video.dataset.audioNeedsGesture !== "1") return;
  try {
    video.muted = false;
    video.volume = 1;
    await video.play();
    delete video.dataset.audioNeedsGesture;
  } catch (error) { console.warn("Audio playback still blocked:", error); }
}, { capture: true });

function sendInput(action, x = 0, y = 0) {
  if (!socket || socket.readyState !== WebSocket.OPEN) return;
  socket.send(JSON.stringify({ type: "input", action, x, y }));
}

function sendKey(action, key) {
  if (!socket || socket.readyState !== WebSocket.OPEN) return;
  socket.send(JSON.stringify({ type: "input", action, key }));
}

function setupTouchControls() {
  // Moonlight-style relative touchpad: finger movement moves the remote cursor
  // by a delta; touching a point never teleports the cursor there.
  const activeTouches = new Map();
  let lastTap = 0;
  let gestureMoved = false;
  let gestureStart = null;
  const sendRelative = (dx, dy) => sendInput("move_relative", dx * 1.65, dy * 1.65);
  video.addEventListener("pointerdown", (event) => {
    if (event.pointerType !== "touch" && event.pointerType !== "pen") return;
    event.preventDefault();
    video.setPointerCapture(event.pointerId);
    activeTouches.set(event.pointerId, {x:event.clientX,y:event.clientY,startX:event.clientX,startY:event.clientY});
    if (activeTouches.size === 1) {
      gestureMoved = false;
      gestureStart = {x:event.clientX,y:event.clientY,time:performance.now()};
    } else if (activeTouches.size === 2) {
      gestureMoved = false;
      gestureStart = {twoFinger:true,time:performance.now()};
    }
  });
  video.addEventListener("pointermove", (event) => {
    const point = activeTouches.get(event.pointerId);
    if (!point) return;
    event.preventDefault();
    const dx = event.clientX - point.x;
    const dy = event.clientY - point.y;
    if (Math.hypot(event.clientX-point.startX,event.clientY-point.startY) > 7) gestureMoved = true;
    if (activeTouches.size === 1) sendRelative(dx,dy);
    point.x = event.clientX; point.y = event.clientY;
  });
  const endTouch = (event) => {
    if (!activeTouches.has(event.pointerId)) return;
    event.preventDefault();
    activeTouches.delete(event.pointerId);
    if (activeTouches.size === 0 && gestureStart) {
      const elapsed = performance.now() - gestureStart.time;
      if (!gestureMoved && elapsed < 450) {
        const now = performance.now();
        if (gestureStart.twoFinger) sendInput("right_click");
        else sendInput("click");
        lastTap = now;
      }
      gestureStart = null;
    }
  };
  video.addEventListener("pointerup",endTouch);
  video.addEventListener("pointercancel",endTouch);

  const toolbar = $("#top-toolbar");
  const handle = $("#toolbar-handle");
  const gamepadPanel = $("#gamepad-panel");
  const keyboardPanel = $("#keyboard-panel");
  const setToolbar = (open) => {
    toolbar.classList.toggle("hidden", !open);
    handle.setAttribute("aria-expanded", String(open));
  };
  handle.addEventListener("click", (event) => {
    event.stopPropagation();
    setToolbar(toolbar.classList.contains("hidden"));
  });
  toolbar.addEventListener("click", (event) => event.stopPropagation());
  gamepadPanel.addEventListener("click", (event) => event.stopPropagation());
  keyboardPanel.addEventListener("click", (event) => event.stopPropagation());
  document.addEventListener("pointerdown", (event) => {
    if (!toolbar.classList.contains("hidden") && !toolbar.contains(event.target) && event.target !== handle) setToolbar(false);
  });
  $("#menu-gamepad").addEventListener("click", () => {
    gamepadPanel.classList.toggle("hidden");
    if (!gamepadPanel.classList.contains("hidden")) keyboardPanel.classList.add("hidden");
    setToolbar(false);
  });
  $("#menu-keyboard").addEventListener("click", () => {
    keyboardPanel.classList.toggle("hidden");
    if (!keyboardPanel.classList.contains("hidden")) gamepadPanel.classList.add("hidden");
    setToolbar(false);
  });
  $("#menu-fullscreen").addEventListener("click", async () => {
    try { if (!document.fullscreenElement) await viewer.requestFullscreen(); } catch (error) { console.warn("Fullscreen unavailable:", error); }
    setToolbar(false);
  });
  $("#menu-exit-fullscreen").addEventListener("click", async () => {
    try { if (document.fullscreenElement) await document.exitFullscreen(); } catch (error) { console.warn("Could not exit fullscreen:", error); }
    setToolbar(false);
  });
  $("#gamepad-close").addEventListener("click", () => gamepadPanel.classList.add("hidden"));
  keyboardPanel.querySelectorAll("[data-key]").forEach((keyButton) => {
    const key = keyButton.dataset.key;
    let pressed = false;
    const down = (event) => {
      event.preventDefault();
      if (pressed) return;
      pressed = true;
      try { keyButton.setPointerCapture(event.pointerId); } catch {}
      sendKey("key_down", key);
      keyButton.classList.add("key-pressed");
    };
    const up = (event) => {
      event.preventDefault();
      if (!pressed) return;
      pressed = false;
      sendKey("key_up", key);
      keyButton.classList.remove("key-pressed");
    };
    keyButton.addEventListener("pointerdown", down);
    keyButton.addEventListener("pointerup", up);
    keyButton.addEventListener("pointercancel", up);
    keyButton.addEventListener("lostpointercapture", () => {
      if (pressed) { pressed = false; sendKey("key_up", key); keyButton.classList.remove("key-pressed"); }
    });
  });
}

function leave() {
  active = false;
  if (statsTimer) { clearInterval(statsTimer); statsTimer = null; }
  if (peer) peer.close();
  if (socket) socket.close();
  peer = null; socket = null; video.srcObject = null;
  viewer.classList.add("hidden");
  button.disabled = false;
}
window.addEventListener("beforeunload", () => {
  if (statsTimer) clearInterval(statsTimer);
  if (socket) socket.close();
});

function startNetworkMonitor(connection) {
  if (statsTimer) clearInterval(statsTimer);
  let lastSent = 0;
  let previousReceived = null;
  let previousLost = null;
  statsTimer = setInterval(async () => {
    if (!socket || socket.readyState !== WebSocket.OPEN || !connection || connection.connectionState === "closed") return;
    try {
      const report = await connection.getStats();
      let inbound = null;
      let rtt = 0;
      report.forEach((stat) => {
        if (stat.type === "inbound-rtp" && stat.kind === "video" && !stat.isRemote) inbound = stat;
        if (stat.type === "candidate-pair" && stat.state === "succeeded" && (stat.selected || stat.nominated)) rtt = Number(stat.currentRoundTripTime || 0);
      });
      if (!inbound) return;
      const received = Number(inbound.packetsReceived || 0);
      const lost = Math.max(0, Number(inbound.packetsLost || 0));
      const deltaReceived = previousReceived === null ? 0 : Math.max(0, received - previousReceived);
      const deltaLost = previousLost === null ? 0 : Math.max(0, lost - previousLost);
      previousReceived = received;
      previousLost = lost;
      const loss = deltaReceived + deltaLost > 0 ? deltaLost / (deltaReceived + deltaLost) : 0;
      const now = performance.now();
      if (now - lastSent >= 1800) {
        socket.send(JSON.stringify({ type: "network", loss, rtt }));
        lastSent = now;
      }
    } catch (error) { console.debug("Network stats unavailable:", error); }
  }, 2000);
}


function setupGamepadInput() {
  let lastSent = "";
  let lastSendAt = 0;
  let connectedIndex = null;
  const touchButtons = new Set();
  const touchBits = {a:0x1000,b:0x2000,x:0x4000,y:0x8000,up:1,down:2,left:4,right:8};
  const buttonBits = [
    0x1000, // A
    0x2000, // B
    0x4000, // X
    0x8000, // Y
    0x0100, // LB
    0x0200, // RB
    0,      // LT (analog)
    0,      // RT (analog)
    0x0020, // Back
    0x0010, // Start
    0x0040, // Left stick
    0x0080, // Right stick
    0x0001, // D-pad up
    0x0002, // D-pad down
    0x0004, // D-pad left
    0x0008  // D-pad right
  ];
  const zeroState = { buttons: 0, lt: 0, rt: 0, lx: 0, ly: 0, rx: 0, ry: 0 };
  const sendState = (state, force = false) => {
    if (!socket || socket.readyState !== WebSocket.OPEN) return;
    const serialized = JSON.stringify(state);
    const now = performance.now();
    if (!force && (serialized === lastSent || now - lastSendAt < 30)) return;
    socket.send(JSON.stringify({ type: "gamepad", ...state }));
    lastSent = serialized;
    lastSendAt = now;
  };
  document.querySelectorAll("#gamepad-panel [data-pad]").forEach((control) => {
    const name = control.dataset.pad;
    if (!touchBits[name]) return;
    let pointerId = null;
    const up = (event) => {
      if (pointerId === null || (event && event.pointerId !== pointerId)) return;
      touchButtons.delete(name); pointerId = null;
      control.classList.remove("key-pressed");
      sendTouchState();
    };
    control.addEventListener("pointerdown", (event) => {
      event.preventDefault(); event.stopPropagation();
      if (pointerId !== null) return;
      pointerId = event.pointerId;
      try { control.setPointerCapture(pointerId); } catch {}
      touchButtons.add(name); control.classList.add("key-pressed"); sendTouchState();
    });
    control.addEventListener("pointerup", (event) => { event.preventDefault(); event.stopPropagation(); up(event); });
    control.addEventListener("pointercancel", up);
    control.addEventListener("lostpointercapture", up);
    control.addEventListener("contextmenu", (event) => event.preventDefault());
  });
  function sendTouchState() {
    let buttons = 0;
    for (const name of touchButtons) buttons |= touchBits[name] || 0;
    sendState({ ...zeroState, buttons }, true);
  }

  const normalizedAxis = (value) => {
    const v = Math.max(-1, Math.min(1, Number(value) || 0));
    return Math.abs(v) < 0.08 ? 0 : Math.round(v * 32767);
  };
  window.addEventListener("gamepadconnected", (event) => {
    event.preventDefault();
    connectedIndex = event.gamepad.index;
    console.info("Waydisplay gamepad:", event.gamepad.id, "mapping:", event.gamepad.mapping);
    $("#connection-state").textContent = "Kontrolcü bağlandı";
    lastSent = "";
  });
  window.addEventListener("gamepaddisconnected", (event) => {
    if (connectedIndex === event.gamepad.index) {
      connectedIndex = null;
      sendState(zeroState, true);
    }
  });
  const poll = () => {
    const pads = navigator.getGamepads ? navigator.getGamepads() : [];
    let pad = connectedIndex == null ? null : pads[connectedIndex];
    if (!pad) {
      pad = Array.from(pads).find((item) => item && item.connected);
      if (pad) connectedIndex = pad.index;
    }
    if (pad && pad.connected) {
      let buttons = 0;
      for (let i = 0; i < buttonBits.length; i++) {
        if (buttonBits[i] && pad.buttons[i] && (pad.buttons[i].pressed || pad.buttons[i].value > 0.5)) buttons |= buttonBits[i];
      }
      const state = {
        buttons,
        lt: Math.round(Math.max(0, Math.min(1, pad.buttons[6]?.value || 0)) * 255),
        rt: Math.round(Math.max(0, Math.min(1, pad.buttons[7]?.value || 0)) * 255),
        lx: normalizedAxis(pad.axes[0]),
        ly: normalizedAxis(-(pad.axes[1] || 0)),
        rx: normalizedAxis(pad.axes[2]),
        ry: normalizedAxis(-(pad.axes[3] || 0))
      };
      for (const name of touchButtons) state.buttons |= touchBits[name] || 0;
      sendState(state);
    } else if (touchButtons.size) {
      let buttons = 0;
      for (const name of touchButtons) buttons |= touchBits[name] || 0;
      sendState({ ...zeroState, buttons });
    }
    requestAnimationFrame(poll);
  };
  if ("getGamepads" in navigator) requestAnimationFrame(poll);
  if (!window.__waydisplayBackGuard) {
    window.__waydisplayBackGuard = true;
    history.pushState({waydisplay:true}, "", location.href);
    window.addEventListener("popstate", () => { if (active) history.pushState({waydisplay:true}, "", location.href); });
    window.addEventListener("keydown", (event) => {
      if (active && ["BrowserBack","GoBack","Escape","Backspace"].includes(event.key)) {
        event.preventDefault(); event.stopImmediatePropagation();
      }
    }, true);
  }
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) sendState(zeroState, true);
  });
}
