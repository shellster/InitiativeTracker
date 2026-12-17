"use strict";

const $ = (id) => document.getElementById(id);
let state = null;
let stateKey = "";
let dragName = null;
let dragEl = null;

function css(c) { return c ? `rgb(${c[0]},${c[1]},${c[2]})` : null; }

async function api(path, body) {
  const res = await fetch(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body || {}),
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    toast(data.error || "request failed");
    return null;
  }
  state = data;
  render(true);
  return data;
}

let loadedAssetsVersion = null;

async function refresh() {
  try {
    const res = await fetch("/api/state");
    state = await res.json();
    // Self-heal: a rebuilt server serves new UI files; reload once.
    if (loadedAssetsVersion === null) {
      loadedAssetsVersion = state.assetsVersion;
    } else if (state.assetsVersion !== loadedAssetsVersion) {
      location.reload();
      return;
    }
    render();
  } catch { /* server restarting */ }
}

function toast(msg) {
  const t = $("toast");
  t.textContent = msg;
  t.classList.remove("hidden");
  clearTimeout(t._h);
  t._h = setTimeout(() => t.classList.add("hidden"), 3500);
}

// ---- rendering ----

function render(force) {
  // Never rebuild the DOM mid-drag: the poll (or a background redraw
  // finishing) would destroy the element being dragged and corrupt the
  // drop. The drop handler re-renders afterwards.
  if (dragEl) return;
  const key = JSON.stringify([state.players, state.enemies, state.enemyBonus,
    state.surprise, state.order, state.round, state.dirty, state.screen]);
  if (!force && key === stateKey) return;
  const changed = key !== stateKey;
  stateKey = key;
  if (!changed && !force) return;

  const focus = document.activeElement;
  const refocus = focus && focus.dataset ? {
    name: focus.dataset.name, field: focus.dataset.field,
    selStart: focus.selectionStart, selEnd: focus.selectionEnd,
  } : null;

  renderHeader();
  renderLCD();
  renderLists();

  if (refocus && refocus.name) {
    const el = document.querySelector(`[data-name="${CSS.escape(refocus.name)}"][data-field="${refocus.field}"]`);
    if (el) {
      el.focus();
      try { el.setSelectionRange(refocus.selStart, refocus.selEnd); } catch {}
    }
  }
}

function renderHeader() {
  const btn = $("btn-display");
  const on = state.screen.displayOn;
  btn.textContent = on ? "Stop Display" : "Start Display";
  btn.className = on ? "stop" : "good";
}

function rowColors(r) {
  const c = state.colors;
  let fg = css(c.defaultFg), bg = css(c.defaultBg);
  if (r.status === "up") { fg = css(c.currentlyUpFg); bg = css(c.currentlyUpBg); }
  else if (r.status === "deck") { fg = css(c.onDeckFg); bg = css(c.onDeckBg); }
  if (r.isEnemy) {
    if (c.enemyFg) fg = css(c.enemyFg);
    // currently-up / on-deck backgrounds are the turn signal and win;
    // the enemy background only marks unhighlighted rows.
    if (c.enemyBg && r.status !== "up" && r.status !== "deck") bg = css(c.enemyBg);
  } else {
    if (c.playerFg) fg = css(c.playerFg);
    if (c.playerBg && r.status !== "up" && r.status !== "deck") bg = css(c.playerBg);
  }
  return { fg, bg };
}

function lcdRowText(r) {
  // The web mock shows full names (the real LCD truncates); CSS ellipsis
  // guards against extreme overflow.
  return { name: r.name, ini: String(r.initiative) };
}

function renderLCD() {
  // The tracker shows the initiative rotated so the current turn is always
  // at the top (the list wraps around like the LCD window, without the row
  // limit). During a surprise round it shows only the surprise-round
  // participants (already front-first). The panel scrolls when there are
  // more rows than fit.
  const surprise = state.round === "Surprise Round";
  const all = surprise ? (state.surprise || []) : (state.order || []);
  let rows = all;
  const upIdx = all.findIndex((r) => r.status === "up");
  if (upIdx > 0) {
    rows = [...all.slice(upIdx), ...all.slice(0, upIdx)];
  }
  $("round-label").textContent = state.built ? state.round : "—";
  $("btn-next").disabled = !state.built;
  $("btn-prev").disabled = !state.built;
  $("screen-bubble").className = "bubble " + (state.screen.displayOn ? "on" : "off");
  const realScreen = state.screen.model !== "LcdEmulated";
  $("draw-indicator").classList.toggle("hidden", !(realScreen && state.screen.drawing));

  const box = $("lcd-rows");
  box.innerHTML = "";
  for (const r of rows) {
    const { fg, bg } = rowColors(r);
    const t = lcdRowText(r);
    const div = document.createElement("div");
    div.className = "lcd-row" + (r.incapacitated ? " incap" : "") + (r.up ? " up-row" : "");
    div.style.color = fg;
    div.style.background = bg;
    div.draggable = true;
    div.dataset.name = r.name;
    const tag = `<span class="${r.isEnemy ? "etag" : "ptag"}">${r.isEnemy ? "ENEMY" : "PLAYER"}</span>`;
    div.innerHTML = `<span class="name">${escapeHtml(t.name)}</span>${tag}<span class="ini">${r.initiative}</span>`;
    div.addEventListener("dragstart", (ev) => {
      dragName = r.name;
      dragEl = div;
      ev.dataTransfer.effectAllowed = "move";
      try { ev.dataTransfer.setData("text/plain", r.name); } catch {}
      // Turn the row into a gap slot after the drag snapshot is captured:
      // the surrounding rows part to show exactly where it will drop.
      setTimeout(() => div.classList.add("gap"), 0);
    });
    div.addEventListener("dragend", () => {
      dragName = null;
      dragEl = null;
      renderLCD(); // restore the layout (a completed drop re-renders itself)
    });
    div.addEventListener("dragover", (ev) => {
      ev.preventDefault();
      if (!dragEl || dragEl === div) return;
      const rect = div.getBoundingClientRect();
      const before = ev.clientY < rect.top + rect.height / 2;
      box.insertBefore(dragEl, before ? div : div.nextSibling);
    });
    div.addEventListener("drop", (ev) => {
      ev.preventDefault();
      if (!dragEl) return;
      // The DOM order after the drag defines the new order: the surprise
      // list during a surprise round, the full order otherwise. The server
      // reorders the matching list.
      const names = [...box.querySelectorAll(".lcd-row")]
        .map((d) => d.dataset.name)
        .filter(Boolean);
      dragName = null;
      dragEl = null;
      api("/api/reorder", { names });
    });
    box.appendChild(div);
  }
  if (!state.built) {
    const div = document.createElement("div");
    div.className = "lcd-row";
    div.style.color = "#555";
    div.style.justifyContent = "center";
    div.style.fontSize = "16px";
    div.textContent = "no initiative built";
    box.appendChild(div);
  }
}

function renderLists() {
  renderEntityTable($("player-rows"), state.players, false);
  renderEntityTable($("enemy-rows"), state.enemies, true);
  $("enemy-bonus").value = state.enemyBonus;
  $("save-dot").classList.toggle("hidden", !state.dirty);
  updateAllSurpriseButtons();
}

function updateAllSurpriseButtons() {
  for (const [id, list] of [["th-surprise-players", state.players], ["th-surprise-enemies", state.enemies]]) {
    const btn = $(id);
    const all = list.length > 0 && list.every((e) => e.surprised);
    btn.classList.toggle("inc-active", all);
  }
}

function renderEntityTable(tbody, entities, isEnemy) {
  tbody.innerHTML = "";
  for (const e of entities) {
    const tr = document.createElement("tr");
    if (!e.active) tr.className = "inactive";
    if (e.incapacitated) tr.classList.add("incap");
    if (e.surprised) tr.classList.add("surprised");

    const chk = document.createElement("td");
    const cb = document.createElement("input");
    cb.type = "checkbox";
    cb.checked = e.active;
    cb.title = "include in initiative";
    cb.onchange = () => api(isEnemy ? "/api/enemy" : "/api/player",
      { name: e.name, active: cb.checked, action: "update" });
    chk.appendChild(cb);

    const nm = document.createElement("td");
    nm.className = "name";
    nm.textContent = e.name;

    const ini = document.createElement("td");
    const num = document.createElement("input");
    num.type = "number";
    num.step = "1";
    num.value = e.initiative;
    num.dataset.name = e.name;
    num.dataset.field = "ini";
    num.onchange = () => api(isEnemy ? "/api/enemy" : "/api/player",
      { name: e.name, initiative: parseInt(num.value, 10) || 0, action: "update" });
    ini.appendChild(num);

    const inc = document.createElement("td");
    const incBtn = document.createElement("button");
    incBtn.textContent = "💤";
    incBtn.className = "rowbtn" + (e.incapacitated ? " inc-active" : "");
    incBtn.title = "incapacitated: struck through and skipped while set";
    incBtn.onclick = () => api(isEnemy ? "/api/enemy" : "/api/player",
      { name: e.name, incapacitated: !e.incapacitated, action: "update" });
    inc.appendChild(incBtn);

    const sur = document.createElement("td");
    const surBtn = document.createElement("button");
    surBtn.textContent = "❗";
    surBtn.className = "rowbtn" + (e.surprised ? " inc-active" : "");
    surBtn.title = "surprise round: acts before normal initiative";
    surBtn.onclick = () => api(isEnemy ? "/api/enemy" : "/api/player",
      { name: e.name, surprised: !e.surprised, action: "update" });
    sur.appendChild(surBtn);

    const del = document.createElement("td");
    const delBtn = document.createElement("button");
    delBtn.className = "rowbtn danger";
    delBtn.textContent = "✕";
    delBtn.title = "delete";
    delBtn.onclick = () => api(isEnemy ? "/api/enemy" : "/api/player",
      { name: e.name, action: "delete" });
    del.appendChild(delBtn);

    tr.append(chk, nm, ini, inc, sur, del);
    tbody.appendChild(tr);
  }
  if (entities.length === 0) {
    const tr = document.createElement("tr");
    tr.innerHTML = `<td colspan="6" class="hint">none</td>`;
    tbody.appendChild(tr);
  }
}

function escapeHtml(s) {
  return s.replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}

// ---- events ----

$("btn-display").onclick = () =>
  api("/api/display", { action: state.screen.displayOn ? "stop" : "start" });
$("btn-prev").onclick = () => api("/api/prev", {});
$("btn-next").onclick = () => api("/api/advance", {});
// ---- confirmation modal ----

let confirmResolve = null;

function askConfirm(message) {
  return new Promise((resolve) => {
    $("confirm-text").textContent = message;
    $("confirm-modal").classList.remove("hidden");
    $("confirm-ok").focus();
    confirmResolve = resolve;
  });
}

function closeConfirm(result) {
  $("confirm-modal").classList.add("hidden");
  if (confirmResolve) {
    confirmResolve(result);
    confirmResolve = null;
  }
}

$("confirm-ok").onclick = () => closeConfirm(true);
$("confirm-cancel").onclick = () => closeConfirm(false);
$("confirm-modal").addEventListener("click", (ev) => {
  if (ev.target.id === "confirm-modal") closeConfirm(false);
});
document.addEventListener("keydown", (ev) => {
  if ($("confirm-modal").classList.contains("hidden")) return;
  if (ev.key === "Escape") closeConfirm(false);
  if (ev.key === "Enter") closeConfirm(true);
});

$("btn-reorder").onclick = async () => {
  if (await askConfirm("Re-sort the initiative order by initiative (players first on ties)? Manually dragged positions will be lost.")) {
    api("/api/rebuild", {});
  }
};
$("btn-restart").onclick = async () => {
  if (await askConfirm("Restart the initiative from the top of round one?")) {
    api("/api/restart", {});
  }
};
$("btn-save").onclick = async () => {
  if (await askConfirm("Save the players, enemies and display settings to the config file?")) {
    api("/api/save", {});
  }
};
$("btn-add-enemy").onclick = async () => {
  const input = $("new-enemy");
  await api("/api/enemy", { action: "add", name: input.value.trim() });
  input.value = "";
  input.focus();
};
$("new-enemy").addEventListener("keydown", (ev) => {
  if (ev.key === "Enter") $("btn-add-enemy").click();
});
$("btn-add-player").onclick = async () => {
  const input = $("new-player");
  const ini = parseInt($("player-ini").value, 10) || 1;
  await api("/api/player", { action: "add", name: input.value.trim(), initiative: ini });
  input.value = "";
  $("player-ini").value = 1;
  input.focus();
};
$("new-player").addEventListener("keydown", (ev) => {
  if (ev.key === "Enter") $("btn-add-player").click();
});
$("th-surprise-players").onclick = () => {
  const value = !state.players.every((e) => e.surprised);
  api("/api/surprise", { group: "players", value });
};
$("th-surprise-enemies").onclick = () => {
  const value = !state.enemies.every((e) => e.surprised);
  api("/api/surprise", { group: "enemies", value });
};
$("enemy-bonus").onchange = (ev) =>
  api("/api/settings", { enemyBonus: parseInt(ev.target.value, 10) || 0 });
$("enemy-bonus").dataset.field = "bonus";
$("enemy-bonus").dataset.name = "enemy-bonus";

// ---- settings modal (gear) ----

function rgbToHex(c) {
  return "#" + c.map((v) => v.toString(16).padStart(2, "0")).join("");
}
function hexToRgb(hex) {
  return [parseInt(hex.slice(1, 3), 16), parseInt(hex.slice(3, 5), 16), parseInt(hex.slice(5, 7), 16)];
}

function openSettings() {
  $("set-model").value = state.screen.model;
  $("set-port").value = state.screen.port || "AUTO";
  $("set-brightness").value = state.screen.brightness;
  $("brightness-value").textContent = state.screen.brightness;
  $("set-simres").value = state.screen.emResolution || "match";
  $("set-tiebreak").value = state.tieBreak || "players";
  const c = state.colors;
  $("col-currently-up-fg").value = rgbToHex(c.currentlyUpFg);
  $("col-currently-up-bg").value = rgbToHex(c.currentlyUpBg);
  $("col-on-deck-fg").value = rgbToHex(c.onDeckFg);
  $("col-on-deck-bg").value = rgbToHex(c.onDeckBg);
  $("col-default-fg").value = rgbToHex(c.defaultFg);
  $("col-default-bg").value = rgbToHex(c.defaultBg);
  const enemyOn = !!c.enemyFg || !!c.enemyBg;
  $("col-enemy-on").checked = enemyOn;
  $("col-enemy-fg").value = rgbToHex(c.enemyFg || c.defaultFg);
  $("col-enemy-bg").value = rgbToHex(c.enemyBg || c.defaultBg);
  const playerOn = !!c.playerFg || !!c.playerBg;
  $("col-player-on").checked = playerOn;
  $("col-player-fg").value = rgbToHex(c.playerFg || c.defaultFg);
  $("col-player-bg").value = rgbToHex(c.playerBg || c.defaultBg);
  $("settings-modal").classList.remove("hidden");
}

function openSimWindow() {
  window.open("http://localhost:5678", "initiative-tracker-screen",
    "width=520,height=380");
}

function saveSettings() {
  const enemyOn = $("col-enemy-on").checked;
  const playerOn = $("col-player-on").checked;
  const body = {
    screenModel: $("set-model").value,
    screenPort: $("set-port").value.trim() || "AUTO",
    screenBrightness: parseInt($("set-brightness").value, 10) || 0,
    emResolution: $("set-simres").value,
    tieBreak: $("set-tiebreak").value,
    colors: {
      currentlyUpFg: hexToRgb($("col-currently-up-fg").value),
      currentlyUpBg: hexToRgb($("col-currently-up-bg").value),
      onDeckFg: hexToRgb($("col-on-deck-fg").value),
      onDeckBg: hexToRgb($("col-on-deck-bg").value),
      defaultFg: hexToRgb($("col-default-fg").value),
      defaultBg: hexToRgb($("col-default-bg").value),
      enemyFg: enemyOn ? hexToRgb($("col-enemy-fg").value) : [],
      enemyBg: enemyOn ? hexToRgb($("col-enemy-bg").value) : [],
      playerFg: playerOn ? hexToRgb($("col-player-fg").value) : [],
      playerBg: playerOn ? hexToRgb($("col-player-bg").value) : [],
    },
  };
  api("/api/screen", body).then((res) => {
    if (res) api("/api/save", {});
    $("settings-modal").classList.add("hidden");
  });
}

$("btn-gear").onclick = openSettings;
$("btn-settings-close").onclick = () => $("settings-modal").classList.add("hidden");
$("settings-modal").addEventListener("click", (ev) => {
  if (ev.target.id === "settings-modal") $("settings-modal").classList.add("hidden");
});
$("btn-settings-save").onclick = saveSettings;
$("set-brightness").addEventListener("input", (ev) => {
  $("brightness-value").textContent = ev.target.value;
});
$("btn-open-sim").onclick = openSimWindow;
$("btn-sim").onclick = openSimWindow;

refresh();
setInterval(refresh, 700);
