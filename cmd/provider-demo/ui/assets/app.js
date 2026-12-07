const state = {
  cases: [],
  active: null,
  live: null,
  traceURL: "", // where a trace opens; empty when the server traces nothing
};

const $ = (id) => document.getElementById(id);

function lines(text) {
  return text.split("\n").map((s) => s.trim()).filter(Boolean);
}

// traceLink appends a link to the trace in the tracing backend (or just the ID
// when the server does not know where traces are read).
function traceLink(el, id) {
  if (!id) return;
  el.append("\n\n");
  if (/^https?:\/\//.test(state.traceURL)) {
    const a = document.createElement("a");
    a.href = state.traceURL + id;
    a.target = "_blank";
    a.rel = "noopener";
    a.textContent = "trace " + id;
    el.append(a);
  } else {
    el.append("trace id: " + id);
  }
}

// showResult prints the call result and, under it, the link to its trace.
function showResult(el, out) {
  const { trace_id, ...rest } = out || {};
  el.textContent = JSON.stringify(rest, null, 2);
  traceLink(el, trace_id);
}

// showError prints a failure and, when the server named it, the trace it is in.
function showError(el, e) {
  el.textContent = String((e && e.message) || e);
  traceLink(el, e && e.traceId);
}

// cell is a table cell; a {text, title} object adds a hover title.
function cell(c) {
  const td = document.createElement("td");
  if (c !== null && typeof c === "object") {
    td.textContent = c.text;
    td.title = c.title;
  } else {
    td.textContent = c;
  }
  return td;
}

function fillTable(box, head, rows) {
  const table = document.createElement("table");
  const tr = document.createElement("tr");
  head.forEach((h) => { const th = document.createElement("th"); th.textContent = h; tr.append(th); });
  table.append(tr);
  rows.forEach((r) => { const row = document.createElement("tr"); r.forEach((c) => row.append(cell(c))); table.append(row); });
  box.replaceChildren(table);
}

async function refreshHub() {
  const [s, l] = await Promise.all([getJSON("/api/hub/sessions"), getJSON("/api/hub/ledger")]);
  const time = (t) => new Date(t).toLocaleTimeString();
  const id = (x) => ({ text: x.id.slice(0, 8), title: x.id });
  fillTable($("hub-sessions"), ["id", "profile", "kind", "state", "turns", "last"],
    s.sessions.map((x) => [id(x), x.profile, x.kind, x.state, x.turns, time(x.last_active)]));
  // A session's ledger record has the session's id: match it with the Sessions panel.
  fillTable($("hub-ledger"), ["id", "at", "profile", "kind", "outcome", "usage"],
    l.records.slice(0, 20).map((x) => [id(x), time(x.at), x.profile + (x.streamed ? " ~" : ""), x.kind,
      x.outcome + (x.err ? ": " + x.err : ""), x.usage]));
}

async function loadRegistry() {
  const r = await getJSON("/api/hub/registry");
  const rows = r.providers.flatMap((p) => p.tiers.map((t) => [p.name, t.tier, t.capabilities.join(", ")]));
  fillTable($("hub-registry"), ["provider", "tier", "capabilities"], rows);
}

async function getJSON(url, opts) {
  const res = await fetch(url, opts);
  const text = await res.text();
  let body;
  try { body = text ? JSON.parse(text) : null; } catch { body = text; }
  if (!res.ok) {
    const err = new Error(typeof body === "string" ? body : (body && body.error) || text || res.statusText);
    err.traceId = res.headers.get("X-Trace-Id") || "";
    throw err;
  }
  return body;
}

function showPanel(kind) {
  for (const id of ["panel-chat", "panel-embed", "panel-rerank", "panel-transcribe", "panel-live"]) {
    $(id).hidden = true;
  }
  if (kind === "llm") $("panel-chat").hidden = false;
  if (kind === "embedding") $("panel-embed").hidden = false;
  if (kind === "reranker") $("panel-rerank").hidden = false;
  if (kind === "transcription") $("panel-transcribe").hidden = false;
  if (kind === "realtime") $("panel-live").hidden = false;
}

function selectCase(c) {
  state.active = c;
  for (const btn of document.querySelectorAll("#cases button")) {
    btn.classList.toggle("active", btn.dataset.id === c.id);
  }
  showPanel(c.kind);
  if (c.kind === "llm") {
    $("chat-title").textContent = c.title;
    $("chat-model").value = c.default_model;
    $("chat-run").dataset.provider = c.provider;
  }
  if (c.kind === "embedding") {
    $("embed-title").textContent = c.title;
    $("embed-model").value = c.default_model;
    $("embed-run").dataset.provider = c.provider;
  }
  if (c.kind === "reranker") {
    $("rerank-model").value = c.default_model;
  }
  if (c.kind === "transcription") {
    $("transcribe-model").value = c.default_model;
  }
  if (c.kind === "realtime") {
    $("live-model").value = c.default_model;
  }
}

function providerLabel(name) {
  return name.charAt(0).toUpperCase() + name.slice(1);
}

// Providers come from the cases, so a new provider needs no UI change.
function providersOf(cases) {
  const seen = [];
  for (const c of cases) {
    if (!seen.includes(c.provider)) seen.push(c.provider);
  }
  return seen;
}

function selectProvider(provider) {
  state.provider = provider;
  for (const tab of document.querySelectorAll("#providers button")) {
    const on = tab.dataset.provider === provider;
    tab.classList.toggle("active", on);
    tab.setAttribute("aria-selected", String(on));
  }
  const nav = $("cases");
  nav.innerHTML = "";
  const own = state.cases.filter((c) => c.provider === provider);
  for (const c of own) {
    const btn = document.createElement("button");
    btn.type = "button";
    btn.textContent = c.title.replace(new RegExp("^" + providerLabel(provider) + "\\s*", "i"), "") || c.title;
    btn.dataset.id = c.id;
    btn.title = c.description;
    btn.addEventListener("click", () => selectCase(c));
    nav.appendChild(btn);
  }
  if (own[0]) selectCase(own[0]);
}

async function init() {
  const status = await getJSON("/api/status");
  state.traceURL = status.trace_url || "";
  const { cases } = await getJSON("/api/cases");
  state.cases = cases;

  const providers = providersOf(cases);
  const missing = providers.filter((p) => !status[`${p}_key`]);
  const el = $("status");
  el.textContent = missing.length ? `API key missing: ${missing.join(", ")}` : "All API keys set";
  el.className = "status " + (missing.length < providers.length ? "ok" : "bad");

  const tabs = $("providers");
  tabs.innerHTML = "";
  for (const p of providers) {
    const tab = document.createElement("button");
    tab.type = "button";
    tab.setAttribute("role", "tab");
    tab.dataset.provider = p;
    tab.textContent = providerLabel(p);
    const dot = document.createElement("span");
    dot.className = "dot " + (status[`${p}_key`] ? "ok" : "bad");
    dot.title = status[`${p}_key`] ? "key set" : "key missing";
    tab.prepend(dot);
    tab.addEventListener("click", () => selectProvider(p));
    tabs.appendChild(tab);
  }
  if (providers[0]) selectProvider(providers[0]);
}

// ---- chat session: open once, then send messages and tool results ----

const sess = { id: null, ids: [], log: [] };

function sessPrint(line, traceId) {
  sess.log.push({ line, traceId });
  const el = $("sess-out");
  el.replaceChildren();
  sess.log.forEach((entry, i) => {
    if (i > 0) el.append("\n");
    el.append(entry.line);
    if (entry.traceId) {
      el.append("  ");
      traceInline(el, entry.traceId);
    }
  });
}

// traceInline is traceLink for a line of the session log.
function traceInline(el, id) {
  if (/^https?:\/\//.test(state.traceURL)) {
    const a = document.createElement("a");
    a.href = state.traceURL + id;
    a.target = "_blank";
    a.rel = "noopener";
    a.textContent = "trace " + id.slice(0, 8);
    el.append(a);
  } else {
    el.append("trace " + id.slice(0, 8));
  }
}

async function postJSON(url, body) {
  return getJSON(url, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body || {}),
  });
}

async function openSession() {
  const provider = $("chat-run").dataset.provider;
  const o = await postJSON(`/api/${provider}/session`, {
    model: $("chat-model").value,
    instructions: $("chat-instructions").value,
    tools: $("chat-tools").checked,
  });
  sess.id = o.id;
  sess.ids.push(o.id);
  return o;
}

function printTurn(t) {
  if (t.text) sessPrint(`assistant: ${t.text}`);
  for (const c of t.tool_calls || []) sessPrint(`tool call: ${c.Name} ${JSON.stringify(c.Args)}`);
  sessPrint(`turn ${t.end}  usage: ${t.usage}`);
}

// sendPrompt sends the prompt and answers tool calls until the turn is done.
async function sendPrompt() {
  let t = await postJSON(`/api/session/${sess.id}/send`, { text: $("chat-prompt").value });
  printTurn(t);
  while (t.end === "tool_calls") {
    const { results } = await postJSON("/api/demo/tools", { session: sess.id, calls: t.tool_calls });
    for (const r of results) sessPrint(`tool result: ${r.Name} ${JSON.stringify(r.Output)}`);
    t = await postJSON(`/api/session/${sess.id}/tool-results`, { results });
    printTurn(t);
  }
}

function sessAction(fn) {
  return async () => {
    try { await fn(); } catch (e) { sessPrint(`error: ${String(e.message || e).trim()}`, e.traceId); }
    refreshHub().catch(() => {});
  };
}

$("sess-open").addEventListener("click", sessAction(async () => {
  const o = await openSession();
  sessPrint(`opened ${o.id.slice(0, 8)} (${o.state})`, o.trace_id);
}));

$("sess-open5").addEventListener("click", sessAction(async () => {
  for (let i = 0; i < 5; i++) {
    try {
      const o = await openSession();
      sessPrint(`opened ${o.id.slice(0, 8)}`, o.trace_id);
    } catch (e) {
      sessPrint(`refused: ${String(e.message || e).trim()}`);
      break;
    }
  }
}));

$("sess-send").addEventListener("click", sessAction(async () => {
  if (!sess.id) throw new Error("open a session first");
  await sendPrompt();
}));

// closeSession closes one session; the page forgets it even when the server
// already did (idle timeout), so a stale id cannot block "close all".
async function closeSession(id) {
  try {
    await postJSON(`/api/session/${id}/close`);
    sessPrint(`closed ${id.slice(0, 8)} (one ledger record written)`);
  } catch (e) {
    sessPrint(`${id.slice(0, 8)} was not open: ${String(e.message || e).trim()}`);
  } finally {
    sess.ids = sess.ids.filter((x) => x !== id);
    sess.id = sess.ids[sess.ids.length - 1] || null;
  }
}

$("sess-close").addEventListener("click", sessAction(async () => {
  if (!sess.id) throw new Error("no session to close");
  await closeSession(sess.id);
}));

$("sess-close-all").addEventListener("click", sessAction(async () => {
  if (sess.ids.length === 0) throw new Error("no sessions to close");
  for (const id of [...sess.ids]) await closeSession(id);
}));

$("chat-run").addEventListener("click", async () => {
  const provider = $("chat-run").dataset.provider;
  $("chat-out").textContent = "running…";
  try {
    const out = await getJSON(`/api/${provider}/chat`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        model: $("chat-model").value,
        instructions: $("chat-instructions").value,
        prompt: $("chat-prompt").value,
        tools: $("chat-tools").checked,
        stream: $("chat-stream").checked,
      }),
    });
    showResult($("chat-out"), out);
  } catch (e) {
    showError($("chat-out"), e);
  }
});

$("embed-run").addEventListener("click", async () => {
  const provider = $("embed-run").dataset.provider;
  $("embed-out").textContent = "running…";
  try {
    const out = await getJSON(`/api/${provider}/embed`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        model: $("embed-model").value,
        input_type: $("embed-input-type").value,
        inputs: lines($("embed-inputs").value),
      }),
    });
    showResult($("embed-out"), out);
  } catch (e) {
    showError($("embed-out"), e);
  }
});

$("rerank-run").addEventListener("click", async () => {
  $("rerank-out").textContent = "running…";
  try {
    const out = await getJSON("/api/cohere/rerank", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        model: $("rerank-model").value,
        query: $("rerank-query").value,
        documents: lines($("rerank-docs").value),
      }),
    });
    showResult($("rerank-out"), out);
  } catch (e) {
    showError($("rerank-out"), e);
  }
});

$("transcribe-run").addEventListener("click", async () => {
  const file = $("transcribe-file").files[0];
  if (!file) {
    $("transcribe-out").textContent = "pick an audio file first";
    return;
  }
  $("transcribe-out").textContent = "running…";
  const form = new FormData();
  form.append("model", $("transcribe-model").value);
  form.append("language", $("transcribe-language").value);
  form.append("file", file, file.name);
  try {
    const out = await getJSON("/api/cohere/transcribe", { method: "POST", body: form });
    showResult($("transcribe-out"), out);
  } catch (e) {
    showError($("transcribe-out"), e);
  }
});

function logLive(line) {
  const el = $("live-out");
  el.textContent += line + "\n";
  el.scrollTop = el.scrollHeight;
}

function formatUsage(u) {
  const x = u || {};
  const n = (v) => (typeof v === "number" ? v : 0);
  const lines = [
    "usage",
    `  prompt_tokens:     ${n(x.PromptTokens)}`,
    `  response_tokens:   ${n(x.ResponseTokens)}`,
    `  thinking_tokens:   ${n(x.ThinkingTokens)}`,
    `  cached_read:       ${n(x.CachedReadTokens)}`,
    `  thoughts_outside:  ${x.ThoughtsOutsideResponse === true}`,
    `  audio_in_tokens:   ${n(x.AudioInTokens)}`,
    `  audio_out_tokens:  ${n(x.AudioOutTokens)}`,
    `  tool_use_prompt:   ${n(x.ToolUsePromptTokens)}`,
    `  audio_in_ms:       ${n(x.AudioInMs)}`,
    `  audio_out_ms:      ${n(x.AudioOutMs)}`,
    `  session_ms:        ${n(x.SessionMs)}`,
  ];
  return lines.join("\n");
}

function floatTo16BitPCM(float32) {
  const out = new Int16Array(float32.length);
  for (let i = 0; i < float32.length; i++) {
    const s = Math.max(-1, Math.min(1, float32[i]));
    out[i] = s < 0 ? s * 0x8000 : s * 0x7fff;
  }
  return out;
}

function downsample(buffer, fromRate, toRate) {
  if (fromRate === toRate) return buffer;
  const ratio = fromRate / toRate;
  const newLen = Math.round(buffer.length / ratio);
  const result = new Float32Array(newLen);
  for (let i = 0; i < newLen; i++) {
    result[i] = buffer[Math.floor(i * ratio)] || 0;
  }
  return result;
}

class PcmPlayer {
  constructor(sampleRate) {
    this.ctx = new AudioContext({ sampleRate });
    this.next = this.ctx.currentTime;
  }
  async resume() { if (this.ctx.state !== "running") await this.ctx.resume(); }
  play(int16) {
    const f32 = new Float32Array(int16.length);
    for (let i = 0; i < int16.length; i++) f32[i] = int16[i] / 0x8000;
    const node = this.ctx.createBufferSource();
    const buf = this.ctx.createBuffer(1, f32.length, this.ctx.sampleRate);
    buf.copyToChannel(f32, 0);
    node.buffer = buf;
    node.connect(this.ctx.destination);
    const start = Math.max(this.ctx.currentTime, this.next);
    node.start(start);
    this.next = start + buf.duration;
  }
  async close() { await this.ctx.close(); }
}

function finishWaiters(live) {
  const waiters = live.waiters || [];
  live.waiters = [];
  for (const done of waiters) done();
}

function waitForSessionEnd(live, ms) {
  if (live.gotUsage || live.gotEnded) return Promise.resolve();
  return new Promise((resolve) => {
    live.waiters = live.waiters || [];
    live.waiters.push(resolve);
    setTimeout(resolve, ms);
  });
}

async function startLive() {
  if (state.live) return;
  $("live-out").textContent = "";
  const params = new URLSearchParams({
    model: $("live-model").value,
    instructions: $("live-instructions").value,
    in_rate: "16000",
    out_rate: "24000",
  });
  const ws = new WebSocket(`${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/api/gemini/live?${params}`);
  ws.binaryType = "arraybuffer";

  // Handlers go on first: the server speaks right after the upgrade, and a
  // message or close that arrives while we await the mic would be lost.
  const live = {
    ws, stream: null, micCtx: null, proc: null, player: null,
    ready: false, ending: false, gotUsage: false, gotEnded: false, waiters: [],
  };
  state.live = live;
  logLive("connecting…");
  $("live-call").disabled = true;
  $("live-hangup").disabled = false;
  $("live-send-text").disabled = false;

  ws.onmessage = async (ev) => {
    if (typeof ev.data !== "string") {
      if (live.ending) return;
      if (!live.player) return;
      live.player.play(new Int16Array(ev.data));
      return;
    }
    const msg = JSON.parse(ev.data);
    if (msg.type === "ready") {
      live.ready = true;
      logLive("ready — speak or send text");
      return;
    }
    if (msg.type === "usage") {
      live.gotUsage = true;
      logLive(msg.text || formatUsage(msg.usage));
      finishWaiters(live);
      return;
    }
    if (msg.type === "usage_delta") {
      logLive(`[usage] ${msg.text || ""}`);
      return;
    }
    if (msg.type === "tool_pending") {
      logLive(`[tool] ${msg.text || "?"}`);
      return;
    }
    if (msg.type === "error") {
      logLive(`error: ${msg.text || ""}`);
      return;
    }
    if (msg.type === "ended") {
      live.gotEnded = true;
      logLive(`ended${msg.text ? ": " + msg.text : ""}`);
      finishWaiters(live);
      await stopLive({ silent: true });
      return;
    }
    logLive(`${msg.type}${msg.role ? " [" + msg.role + "]" : ""}${msg.text ? ": " + msg.text : ""}`);
  };
  ws.onopen = () => logLive("ws open");
  ws.onerror = () => logLive("ws error");
  ws.onclose = () => {
    logLive("ws closed");
    finishWaiters(live);
    stopLive({ silent: true });
  };


  try {
    live.stream = await navigator.mediaDevices.getUserMedia({ audio: true });
    logLive("mic ok");
  } catch (e) {
    logLive(`mic: ${e.message || e} (allow microphone for this page)`);
    await stopLive({ silent: true });
    return;
  }

  if (live.ending) {
    // The server ended the session while we waited for the mic.
    live.stream.getTracks().forEach((t) => t.stop());
    return;
  }

  const micCtx = new AudioContext();
  const source = micCtx.createMediaStreamSource(live.stream);
  const proc = micCtx.createScriptProcessor(4096, 1, 1);
  const player = new PcmPlayer(24000);
  await player.resume();
  Object.assign(live, { micCtx, proc, player });

  proc.onaudioprocess = (ev) => {
    if (!live.ready || live.ending || ws.readyState !== WebSocket.OPEN) return;
    const input = ev.inputBuffer.getChannelData(0);
    const down = downsample(input, micCtx.sampleRate, 16000);
    const pcm = floatTo16BitPCM(down);
    ws.send(pcm.buffer);
  };
  const mute = micCtx.createGain();
  mute.gain.value = 0;
  source.connect(proc);
  proc.connect(mute);
  mute.connect(micCtx.destination);
}

async function stopLive(opts = {}) {
  const live = state.live;
  if (!live) return;
  if (live.ending && !opts.silent) return;

  const first = !live.ending;
  live.ending = true;
  live.ready = false;

  try { live.proc?.disconnect(); } catch {}
  try { await live.micCtx?.close(); } catch {}
  live.stream?.getTracks().forEach((t) => t.stop());
  try { await live.player?.close(); } catch {}

  if (first && !opts.silent && live.ws.readyState === WebSocket.OPEN) {
    try { live.ws.send(JSON.stringify({ type: "hangup" })); } catch {}
    await waitForSessionEnd(live, 5000);
  }

  try {
    if (live.ws.readyState === WebSocket.OPEN || live.ws.readyState === WebSocket.CONNECTING) {
      live.ws.close();
    }
  } catch {}

  if (state.live === live) state.live = null;
  $("live-call").disabled = false;
  $("live-hangup").disabled = true;
  $("live-send-text").disabled = true;
}

$("live-call").addEventListener("click", () => startLive().catch((e) => logLive(String(e.message || e))));
$("live-hangup").addEventListener("click", () => stopLive());
$("live-send-text").addEventListener("click", () => {
  const live = state.live;
  if (!live || live.ending || live.ws.readyState !== WebSocket.OPEN) return;
  const text = $("live-text").value.trim();
  if (!text) return;
  live.ws.send(JSON.stringify({ type: "text", text }));
  logLive(`[you] ${text}`);
  $("live-text").value = "";
});

loadRegistry().catch(() => {});
refreshHub().catch(() => {});
setInterval(() => refreshHub().catch(() => {}), 2000);

init().catch((e) => {
  $("status").textContent = String(e.message || e);
  $("status").className = "status bad";
});
