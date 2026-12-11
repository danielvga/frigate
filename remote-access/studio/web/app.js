"use strict";

const $ = (id) => document.getElementById(id);
const show = (id, on) => $(id).classList.toggle("hidden", !on);
let state = null;
let pending = null; // camera being added: { xaddr, host, label }
let lastInfo = null;
let remoteLoaded = false;

async function api(path, body) {
  const opts = body === undefined
    ? {}
    : { method: "POST", headers: { "Content-Type": "application/json", "X-Comodoro": "1" }, body: JSON.stringify(body) };
  const res = await fetch(path, opts);
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || "Erro " + res.status);
  return data;
}

function toast(msg, error) {
  const t = $("toast");
  t.textContent = msg;
  t.classList.toggle("error", !!error);
  show("toast", true);
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => show("toast", false), 4500);
}

function setTag(id, text, cls) {
  const el = $(id);
  el.textContent = text;
  el.className = "tag " + (cls || "");
}

function link(id, url) {
  const a = $(id);
  a.textContent = url || "—";
  if (url) a.href = url; else a.removeAttribute("href");
}

function render(s) {
  state = s;
  const hasFolder = !!s.data_dir;
  show("sec-folder", true);
  if (!$("folder").value) $("folder").value = s.data_dir || s.suggested_dir;
  $("folder-current").textContent = hasFolder ? "Gravando em: " + s.data_dir : "";
  $("btn-choose").classList.toggle("hidden", s.os !== "darwin");

  const dockerOk = s.docker_installed && s.docker_running;
  show("sec-docker", hasFolder && !dockerOk);
  show("docker-missing", !s.docker_installed);
  show("docker-stopped", s.docker_installed && !s.docker_running);

  show("sec-rec", hasFolder && dockerOk);
  show("sec-cams", hasFolder);
  show("sec-remote", hasFolder);

  const busy = s.job && s.job.running;
  if (s.frigate_running) setTag("rec-state", "Gravando", "ok");
  else setTag("rec-state", "Desligada", "bad");
  $("btn-start").disabled = busy || s.frigate_running;
  $("btn-stop").disabled = busy || !s.frigate_running;
  $("btn-start").textContent = s.cameras && s.cameras.length ? "Ligar gravação" : "Ligar gravador";
  link("local-url", s.local_url);
  link("lan-url", s.lan_url);
  $("admin-pass").textContent = s.admin_password || "—";

  const pill = $("pill");
  if (!hasFolder) { pill.textContent = "Configuração inicial"; pill.className = "pill warn"; }
  else if (!dockerOk) { pill.textContent = "Motor desligado"; pill.className = "pill bad"; }
  else if (s.frigate_running) { pill.textContent = "Gravando " + (s.cameras || []).length + " câmera(s)"; pill.className = "pill ok"; }
  else { pill.textContent = "Gravação desligada"; pill.className = "pill bad"; }

  const list = $("cam-list");
  list.innerHTML = "";
  if (!s.cameras || !s.cameras.length) {
    const li = document.createElement("li");
    li.className = "empty";
    li.textContent = "Nenhuma câmera ainda. Clique em Procurar câmeras na rede.";
    list.appendChild(li);
  } else {
    for (const name of s.cameras) {
      const li = document.createElement("li");
      const span = document.createElement("span");
      span.textContent = name;
      const btn = document.createElement("button");
      btn.className = "danger";
      btn.textContent = "Remover";
      btn.onclick = () => removeCamera(name);
      li.append(span, btn);
      list.appendChild(li);
    }
  }

  if (s.remote_enabled) setTag("remote-state", s.tunnel_running ? "Conectado" : "Ativado, desconectado", s.tunnel_running ? "ok" : "warn");
  else setTag("remote-state", "Desativado", "");
  link("remote-url", s.remote_url);
  if (hasFolder && !remoteLoaded) loadRemote();

  const job = s.job || {};
  show("sec-job", !!job.name);
  $("job-name").textContent = job.name || "";
  if (job.running) setTag("job-state", "em andamento", "busy");
  else if (job.error) setTag("job-state", "erro", "bad");
  else setTag("job-state", "concluído", "ok");
  $("job-log").textContent = (job.lines || []).join("\n") + (job.error ? "\n" + job.error : "");
}

async function refresh() {
  try { render(await api("/api/status")); }
  catch (e) { $("pill").textContent = "Sem conexão com o Studio"; $("pill").className = "pill bad"; }
}

async function loadRemote() {
  remoteLoaded = true;
  try {
    const r = await api("/api/remote");
    $("r-host").value = r.vps_host || "";
    $("r-id").value = r.client_id || "";
    $("r-frp").value = r.frp_token || "";
    $("r-token").value = r.client_token || "";
    $("r-enabled").checked = !!r.enabled;
  } catch (e) { remoteLoaded = false; }
}

async function run(btn, fn) {
  btn.disabled = true;
  try { await fn(); } catch (e) { toast(e.message, true); }
  finally { btn.disabled = false; refresh(); }
}

$("btn-choose").onclick = () => run($("btn-choose"), async () => {
  const r = await api("/api/choose-folder", {});
  if (r.path) $("folder").value = r.path;
});
$("btn-folder").onclick = () => run($("btn-folder"), async () => {
  await api("/api/folder", { path: $("folder").value });
  toast("Pasta configurada");
});
$("btn-start").onclick = () => run($("btn-start"), async () => {
  await api("/api/start", {});
  toast("Ligando. Na primeira vez o download leva alguns minutos.");
});
$("btn-stop").onclick = () => run($("btn-stop"), () => api("/api/stop", {}));
$("btn-copy-pass").onclick = () => {
  if (state && state.admin_password) navigator.clipboard.writeText(state.admin_password).then(() => toast("Senha copiada"));
};

$("btn-discover").onclick = () => run($("btn-discover"), async () => {
  $("btn-discover").textContent = "Procurando…";
  try {
    const devices = await api("/api/discover", {});
    const list = $("found-list");
    list.innerHTML = "";
    show("found", true);
    if (!devices.length) {
      const li = document.createElement("li");
      li.className = "empty";
      li.textContent = "Nenhuma câmera respondeu. Confira se o ONVIF está ativado na câmera, ou adicione pelo IP.";
      list.appendChild(li);
      return;
    }
    for (const d of devices) {
      const li = document.createElement("li");
      const info = document.createElement("div");
      const title = document.createElement("div");
      title.textContent = d.name || d.hardware || "Câmera";
      const meta = document.createElement("div");
      meta.className = "meta";
      meta.textContent = d.ip + (d.hardware && d.name ? " · " + d.hardware : "");
      info.append(title, meta);
      const btn = document.createElement("button");
      btn.className = "secondary";
      btn.textContent = "Adicionar";
      btn.onclick = () => startAdd({ xaddr: d.xaddr, label: d.name || "Câmera " + d.ip.split(".").pop(), ip: d.ip });
      li.append(info, btn);
      list.appendChild(li);
    }
  } finally {
    $("btn-discover").textContent = "Procurar câmeras na rede";
  }
});

$("btn-manual").onclick = () => {
  const host = $("manual-host").value.trim();
  if (!host) return toast("Digite o IP da câmera", true);
  startAdd({ host, label: "Câmera " + host.split(":")[0].split(".").pop(), ip: host });
};

function startAdd(target) {
  pending = target;
  lastInfo = null;
  $("add-title").textContent = "Adicionar câmera " + target.ip;
  $("cam-pass").value = "";
  show("streams", false);
  show("add", true);
  $("cam-pass").focus();
  $("add").scrollIntoView({ behavior: "smooth", block: "center" });
}

$("btn-cancel").onclick = () => { pending = null; show("add", false); };

function describe(s) {
  const res = s.width && s.height ? s.width + "×" + s.height : "resolução desconhecida";
  return s.profile + " (" + res + ")";
}

$("btn-connect").onclick = () => run($("btn-connect"), async () => {
  if (!pending) return;
  $("btn-connect").textContent = "Conectando…";
  try {
    const info = await api("/api/inspect", {
      xaddr: pending.xaddr || "", host: pending.host || "",
      username: $("cam-user").value, password: $("cam-pass").value,
    });
    lastInfo = info;
    $("cam-model").textContent = [info.manufacturer, info.model].filter(Boolean).join(" ") || "Câmera conectada";
    if (!$("cam-name").value) $("cam-name").value = pending.label;
    for (const id of ["sel-record", "sel-detect"]) {
      const sel = $(id);
      sel.innerHTML = "";
      info.streams.forEach((s, i) => {
        const o = document.createElement("option");
        o.value = i;
        o.textContent = describe(s);
        sel.appendChild(o);
      });
    }
    $("sel-record").value = 0;
    $("sel-detect").value = info.streams.length - 1;
    show("streams", true);
  } finally {
    $("btn-connect").textContent = "Conectar";
  }
});

$("btn-save-cam").onclick = () => run($("btn-save-cam"), async () => {
  if (!lastInfo) return;
  const rec = lastInfo.streams[$("sel-record").value];
  const det = lastInfo.streams[$("sel-detect").value];
  const r = await api("/api/cameras", { label: $("cam-name").value || pending.label, record_uri: rec.uri, detect_uri: det.uri });
  toast("Câmera " + r.name + " adicionada");
  pending = null;
  $("cam-name").value = "";
  show("add", false);
});

async function removeCamera(name) {
  if (!window.confirm("Remover a câmera " + name + "? As gravações já feitas continuam no disco.")) return;
  try { await api("/api/cameras/remove", { name }); toast("Câmera removida"); }
  catch (e) { toast(e.message, true); }
  refresh();
}

$("btn-remote").onclick = () => run($("btn-remote"), async () => {
  await api("/api/remote", {
    vps_host: $("r-host").value, client_id: $("r-id").value,
    frp_token: $("r-frp").value, client_token: $("r-token").value,
    enabled: $("r-enabled").checked,
  });
  toast("Acesso remoto salvo");
});

$("btn-quit").onclick = async () => {
  if (!window.confirm("Fechar o Comodoro Studio? A gravação continua funcionando.")) return;
  try { await api("/api/quit", {}); } catch (e) { /* closing */ }
  document.body.innerHTML = "<main><section class=card><h2>Comodoro Studio fechado</h2><p class=muted>A gravação continua. Para voltar, abra o Comodoro Studio de novo.</p></section></main>";
};

refresh();
setInterval(refresh, 3000);
