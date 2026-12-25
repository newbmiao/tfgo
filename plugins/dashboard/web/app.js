const commandPrefix = "tf";
const db = JSON.parse(document.getElementById("inventory").textContent),
  $ = (s) => document.querySelector(s),
  keys = Object.keys;
const esc = (v) =>
  String(v)
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;");
const names = [
    "Resources",
    "Access & links",
    "Terraform internals",
    "Outputs",
  ],
  cols = [
    "Name / block",
    "Resource type",
    "Stack",
    "Env",
    "Resource group",
    "Region",
  ];
const norm = (s) =>
  s
    .toLowerCase()
    .replace(/[_.:/-]+/g, " ")
    .trim();
const rules = RESOURCE_RULES_HERE || {};
const pretty = (t) =>
  rules[t]?.Label ||
  t.replaceAll("_", " ").replace(/\b\w/g, (c) => c.toUpperCase());
const envNames = [...new Set(Object.values(db).flatMap(keys))];
const list = [];
for (const [path, stack] of Object.entries(db)) {
  for (const [env, d] of Object.entries(stack)) {
    for (const [name, t, sensitive, view] of d?.outputs || []) {
      const stackName = path.split("/")[1];
      const target =
        env === "base" ? ["b", stackName] : ["i", stackName, env];
      const cmd = [...target, name].every((x) =>
        /^[a-zA-Z0-9_][a-zA-Z0-9_-]*$/.test(x),
      )
        ? [commandPrefix, ...target, "output", name].join(" ")
        : "";
      const text = view ? JSON.stringify(view.data) : "";
      const status = sensitive
        ? "Sensitive"
        : !view
          ? "Hidden"
          : view.partial
            ? "Partial"
            : "Available";
      const fields = [
        name,
        "Output · " + t,
        stackName,
        env,
        status,
        "Copy",
      ];
      list.push({
        id: list.length,
        k: 3,
        t,
        name,
        path,
        env,
        fields,
        cmd,
        sensitive,
        view,
        time: d.time,
        index: norm(
          [
            path,
            env,
            "outputs",
            name,
            t,
            status,
            text,
            sensitive ? "sensitive" : "standard",
          ].join(" "),
        ),
      });
    }
    const offset = list.length,
      blocks = new Map();
    for (const [k, t, name, rg, loc, block, taint, info = {}] of d?.rows ||
      []) {
      const key = block.replaceAll("[*]", "");
      if (!blocks.has(key)) blocks.set(key, { count: 0 });
      const group = blocks.get(key);
      group.count++;
      const title = info.subnet || name || block.split(".").pop(),
        fields = [title, pretty(t), path.split("/")[1], env, rg, loc];
      list.push({
        id: list.length,
        k,
        t,
        name: info.subnet || name,
        path,
        env,
        rg,
        loc,
        block,
        taint,
        info,
        offset,
        graphIndex: d.start + list.length - offset,
        group,
        fields,
        time: d.time,
        index: norm(
          [
            path,
            env,
            names[k],
            t,
            block,
            info.subnet,
            info.vnet,
            info.nsg,
            info.nsgRG,
            info.protocol,
            info.direction,
            info.access,
            info.ports,
            ...fields,
          ].join(" "),
        ),
      });
      group.first ??= list[list.length - 1];
    }
  }
}
// Preserve original row IDs for copy and detail actions.
const priority = (r) => rules[r.t]?.Order || Number.MAX_SAFE_INTEGER;
const defaultOrder = [...list].sort(
  (a, b) =>
    Number(b.k === 3) - Number(a.k === 3) ||
    Number(!a.name) - Number(!b.name) ||
    a.k - b.k ||
    priority(a) - priority(b) ||
    a.t.localeCompare(b.t) ||
    a.fields[0].localeCompare(b.fields[0]),
);
const stackNames = new Set(keys(db).map((p) => p.split("/")[1]));
const size = 60;
let grouped = true,
  opened = new Set(),
  limits = {},
  groups = [],
  display = [],
  useGroups = false;
let byWorkspace = false;
const typeKey = (r) => (r.k === 3 ? "output:" + r.name : r.t);
const groupKey = (r) =>
  typeKey(r) + (byWorkspace ? "|" + r.path + "|" + r.env : "");
const stable = (r) =>
  r &&
  JSON.stringify([
    r.path,
    r.env,
    r.info?.instance || [r.block, r.name, r.info?.address, r.t],
  ]);
const network = new Map();
for (const r of list) {
  if (r.info?.link == null) continue;
  const key = r.path + "/" + r.env + "/" + r.info.link;
  if (!network.has(key)) network.set(key, []);
  r.related = network.get(key);
  r.related.push(r);
}
const stale = (r) => db[r.path][r.env]?.stale;
function status(r) {
  return stale(r)
    ? "Last snapshot"
    : r.taint
      ? "Tainted"
      : "Recorded in state";
}
function stateNote(r) {
  return (
    '<span class="minor">' +
    esc(status(r)) +
    " · " +
    esc(r.time) +
    "</span>"
  );
}
function evidence(r) {
  const q = query().toLowerCase();
  if (!q) return "";
  if (
    r.block &&
    r.block.toLowerCase().includes(q) &&
    !r.fields.some((f) => String(f).toLowerCase().includes(q))
  )
    return "Block · " + r.block.split(".").pop();
  return "";
}
function highlight(value) {
  const s = String(value),
    q = query(),
    i = s.toLowerCase().indexOf(q.toLowerCase());
  return !q || i < 0
    ? esc(s)
    : esc(s.slice(0, i)) +
        "<mark>" +
        esc(s.slice(i, i + q.length)) +
        "</mark>" +
        esc(s.slice(i + q.length));
}
function ruleLine(r) {
  const i = r.info;
  return [i.priority, i.direction, i.access, i.protocol, i.ports]
    .filter(Boolean)
    .join(" · ");
}
function relatedRules(r) {
  return (r.related || [])
    .filter((x) => x.info.priority)
    .sort((a, b) => a.info.priority - b.info.priority);
}
function networkDetails(r) {
  const i = r.info;
  if (!i?.nsg) return "";
  const bindings = (r.related || []).filter((x) => x.info.subnet);
  const cards = [
    ["Subnet", i.subnet || bindings.map((x) => x.info.subnet).join(", ")],
    [
      "Virtual network",
      i.vnet || [...new Set(bindings.map((x) => x.info.vnet))].join(", "),
    ],
    ["Network security group", i.nsg],
    ["NSG Resource group", i.nsgRG],
  ];
  const rules = i.priority ? [r] : relatedRules(r);
  return (
    '<div class="links">' +
    cards
      .filter((c) => c[1])
      .map(
        ([k, v]) =>
          "<div><small>" + k + "</small>" + highlight(v) + "</div>",
      )
      .join("") +
    "</div>" +
    (rules.length
      ? '<div class="rules head"><span>Priority</span><span>Rule</span><span>Direction</span><span>Action</span><span>Protocol / target port</span></div>' +
        rules
          .map(
            (x) =>
              '<div class="rules">' +
              [
                x.info.priority,
                x.name,
                x.info.direction,
                x.info.access,
                x.info.protocol + " / " + x.info.ports,
              ]
                .map((v) => "<span>" + esc(v || "—") + "</span>")
                .join("") +
              "</div>",
          )
          .join("")
      : "")
  );
}

let showInternal = false;
let path = "",
  tab = 0,
  env = "",
  type = "",
  rg = "",
  page = 0,
  sort = -1,
  dir = 1,
  openId = -1,
  result = [],
  previous = null;
const query = () => $("#find").value.trim();
function reset() {
  env = type = rg = "";
  sort = -1;
  dir = 1;
  page = 0;
  openId = -1;
}
function toggleInternal() {
  showInternal = !showInternal;
  $("#internal").setAttribute("aria-checked", String(showInternal));
  if (!showInternal) {
    if (tab === 2) tab = query() ? -1 : 0;
    if (previous?.tab === 2)
      previous = { path: previous.path, tab: 0, env: "", type: "", rg: "" };
  }
  reset();
  render();
}
function pick(p) {
  path = p;
  tab = query() ? tab : tab === 3 || tab === 2 ? tab : 0;
  reset();
  $("aside").classList.remove("open");
  render();
}
function search() {
  if (query()) {
    if (!previous) previous = { path, tab, env, type, rg };
    path = "";
    tab = -1;
    reset();
  } else if (previous) {
    reset();
    ({ path, tab, env, type, rg } = previous);
    previous = null;
  }
  render();
}
$("#find").oninput = search;
document.onkeydown = (e) => {
  if (e.target.closest("dialog[open]")) return;
  if (e.key == "/" && e.target.tagName != "INPUT") {
    e.preventDefault();
    $("#find").focus();
    $("#find").select();
  }
  if (e.key == "Escape") {
    $("#find").value = "";
    search();
    $("aside").classList.remove("open");
  }
};
function nav(hits) {
  const counts = {};
  for (const r of hits) counts[r.path] = (counts[r.path] || 0) + 1;
  function btn(p, text, count) {
    return (
      '<button class="' +
      (path === p ? "on" : "") +
      '" onclick="pick(\'' +
      p +
      "')\">" +
      text +
      "<small>" +
      count +
      "</small></button>"
    );
  }
  const closed = new Set(
    [...document.querySelectorAll("nav details:not([open])")].map(
      (d) => d.id,
    ),
  );
  $("nav").innerHTML =
    btn("", "▦　All workspaces", hits.length) +
    ["base", "infra"]
      .map((g) => {
        const paths = keys(db).filter((p) => p.startsWith(g + "/"));
        return (
          '<details id="' +
          g +
          '" ' +
          (closed.has(g) && !query() ? "" : "open") +
          "><summary>" +
          g +
          "/</summary>" +
          paths
            .map((p) =>
              btn(
                p,
                '<span style="color:#8ba2c8">▱</span>' + p.split("/")[1],
                Object.values(db[p]).some(Boolean) ? counts[p] || 0 : "—",
              ),
            )
            .join("") +
          "</details>"
        );
      })
      .join("");
}
function choose(field, label, options, value) {
  const choices = [...new Set(options.filter(Boolean))];
  if (!value && choices.length < 2) return "";
  return (
    '<select aria-label="' +
    label +
    '" onchange="' +
    field +
    '=this.value;render()"><option value="">' +
    label +
    "</option>" +
    choices
      .sort()
      .map(
        (x) =>
          '<option value="' +
          esc(x) +
          '" ' +
          (value === x ? "selected" : "") +
          ">" +
          esc(
            field == "env"
              ? x.toUpperCase()
              : field == "type"
                ? pretty(x)
                : x,
          ) +
          "</option>",
      )
      .join("") +
    "</select>"
  );
}
const { runs, reports } = RUNS_HERE;
const byReport = new Map(runs.filter(r => r.href).map(r => [r.href, r]));
function outcome(value) {
  const tone = /FAIL|EXIT|ERROR/.test(value) ? "error"
    : /PARTIAL|CANCEL|INTERRUPT/.test(value) ? "warn"
    : /^(APPLIED|OK|SUCCESS)$/.test(value) ? "ok"
    : value === "CHANGES" ? "change" : "";
  return `<b class="tf-badge ${tone}">${esc(value)}</b>`;
}
function renderRuns(words) {
  const panel = $("#runs");
  const rows = runs.filter(r =>
    (!path || r.path === path) && (!env || r.env === env) &&
    words.every(w => norm([r.path, r.env, r.op, r.result, r.source, r.planId, r.details, r.operations].join(" ")).includes(w))
  );
  const visibleReports = reports.filter(r => {
    const run = byReport.get(r.href);
    return (!path || r.path === path) && (!env || r.env === env) &&
      words.every(w => norm([r.path, r.env, r.op, run?.result, run?.source, run?.planId, run?.details, run?.operations].join(" ")).includes(w));
  });
  $("#reviews").hidden = !visibleReports.length;
  $("#reviews summary").textContent = "Plan Reviews · " + visibleReports.length;
  $("#reviews > div").innerHTML = visibleReports.map((r, i) => {
    const run = byReport.get(r.href);
    const title = r.path + (r.env === "base" ? "" : " · " + r.env);
    const label = run ? outcome(run.result) : "";
    return `<a href="${esc(r.href)}" target="_blank" rel="noopener">
      <time title="${esc(r.time)}">${esc(r.time.slice(5,19).replace("T"," "))}</time>
      <strong>${esc(title)}</strong><span class="operation">${esc(run?.op || r.op)}</span>${label}
      <span class="open-report">${i ? "Open" : "Latest report"} ↗</span></a>`;
  }).join("") || "<p>No saved plan reviews for this selection.</p>";
  panel.hidden = !rows.length;
  panel.innerHTML = `<summary>Recent runs · ${rows.length} <small>RANGE_HERE${runStats(rows.map(r=>r.ms))}</small></summary><div>` +
    rows.map(r => {
      const link = r.href ? `<a target="_blank" rel="noopener" href="${esc(r.href)}">Review ↗</a>` : "";
      const row = `<time>${esc(r.time)}</time>
        <strong>${esc(r.path)}${r.env === "base" ? "" : " · " + esc(r.env)}</strong>
        <span class="operation">${esc(r.op)}</span>${outcome(r.result)}
        <small class="metrics" title="${esc(r.metrics)}">${esc(r.total)} · ${esc(r.source)}</small>
        <span class="changes">${r.summary ? "<small>Plan " + esc(r.summary) + "</small>" : ""}
        ${r.actual ? "<small>Apply " + esc(r.actual) + "</small>" : ""}</span>`;
      if (!r.details?.trim() && !r.actual) return `<div class="run-line">${row}${link}</div>`;
      return `<details data-key="${esc(r.key)}"><summary>${row}</summary>
        <code>${esc(r.metrics)}${r.planId ? " · " + esc(r.planId) : ""}</code>
        ${r.details ? "<code>Planned · " + esc(r.details) + "</code>" : ""}
        ${(r.operations || []).map(op => `<code class="${op.startsWith("FAILED ") ? "failed" : ""}">` + esc(op) + "</code>").join("")}${link}</details>`;
    }).join("") + "</div>";
}
function render() {
  const words = norm(query()).split(/\s+/).filter(Boolean);
  const hits = (sort < 0 ? defaultOrder : list).filter(
    (r) =>
      (showInternal || r.k !== 2) &&
      words.every((w) => {
        if (envNames.includes(w)) return r.env === w;
        if (w === "infra") return r.path.startsWith("infra/");
        if (words.length > 1 && stackNames.has(w)) return r.fields[2] === w;
        return r.index.includes(w);
      }),
  );
  const includeOutputs = Boolean(query());
  nav(
    tab >= 0 && includeOutputs
      ? hits.filter((r) => r.k === tab)
      : tab === 3 || tab === 2
        ? hits.filter((r) => r.k === tab)
        : hits.filter((r) => includeOutputs || r.k !== 3),
  );
  const scoped = hits.filter((r) => !path || path === r.path);
  const workspaces = Object.values(
    path ? { [path]: db[path] } : db,
  ).flatMap(Object.values);
  const missing = workspaces.filter((x) => !x).length;
  $("h1").textContent =
    path || (query() ? "Search results" : "Resource inventory");
  $("#coverage").textContent =
    (query()
      ? new Set(scoped.map((r) => r.path + r.env)).size
      : workspaces.length) +
    (workspaces.length === 1 ? " workspace" : " workspaces") +
    (missing ? " · " + missing + " unavailable" : "");
  $("#stamp").textContent = path
    ? Object.entries(db[path])
        .map(([e, d]) => e.toUpperCase() + " " + (d?.time || "Unavailable"))
        .join("　")
    : "";
  const counts = [0, 0, 0, 0];
  for (const r of scoped) counts[r.k]++;
  const visible = scoped.filter((r) =>
    tab < 0 ? includeOutputs || r.k !== 3 : r.k === tab,
  );
  $("#grid").classList.toggle("outputs", tab === 3);
  if (env && !visible.some((r) => r.env === env)) env = "";
  renderRuns(words);
  if (type && !visible.some((r) => r.t === type)) type = "";
  if (rg && (tab === 3 || !visible.some((r) => r.rg === rg))) rg = "";
  const filtered = visible.filter(
    (r) =>
      (!env || r.env === env) &&
      (!type || r.t === type) &&
      (!rg || r.rg === rg),
  );
  $("#tabs").innerHTML = [
    includeOutputs ? "All" : "All instances",
    ...names,
  ]
    .map((n, i) =>
      i === 3 && !showInternal
        ? ""
        : '<button class="' +
          (tab == i - 1 ? "on" : "") +
          '" onclick="tab=' +
          (i - 1) +
          ";type=rg='';render()\">" +
          n +
          "<span>" +
          (i
            ? counts[i - 1]
            : scoped.length - (includeOutputs ? 0 : counts[3])) +
          "</span></button>",
    )
    .join("");
  const active = visible;
  const totals = {};
  for (const r of active)
    if ((!type || type === r.t) && (!rg || rg === r.rg))
      totals[r.env] = (totals[r.env] || 0) + 1;
  const split = envNames
    .filter((e) => totals[e])
    .map((e) => e.toUpperCase() + " " + totals[e])
    .join("　");
  const snapshotCount = workspaces.filter((w) => w?.stale).length;
  const alerts = filtered.filter((r) => r.taint).length;
  $("#health").className = snapshotCount || alerts || missing ? "warn" : "";
  $("#health").textContent = [
    snapshotCount ? snapshotCount + " using previous snapshots" : "",
    alerts
      ? alerts + " tainted"
      : !missing && !snapshotCount
        ? "● State loaded"
        : "",
  ]
    .filter(Boolean)
    .join(" · ");
  $("#filters").innerHTML =
    choose(
      "env",
      "All environments",
      active.map((r) => r.env),
      env,
    ) +
    choose(
      "type",
      "All types",
      active.map((r) => r.t),
      type,
    ) +
    (tab === 3
      ? ""
      : choose(
          "rg",
          "All resource groups",
          active.map((r) => r.rg).filter(Boolean),
          rg,
        )) +
    '<button id="clear" onclick="reset();render()">Reset</button><button id="mode" onclick="grouped=!grouped;render()">' +
    (grouped ? "List view" : "Group by type") +
    '</button><small class="right">' +
    (env ? "" : split + "　") +
    "" +
    filtered.length +
    (filtered.length === 1 ? " match" : " matches") +
    "</small>";
  result = filtered;
  if (sort >= 0) {
    result.sort(
      (a, b) => dir * a.fields[sort].localeCompare(b.fields[sort]),
    );
  }
  byWorkspace =
    result.length > 20 && new Set(result.map(typeKey)).size === 1;
  if (query()) {
    const count = new Set(result.map((r) => r.path + "/" + r.env)).size;
    $("#coverage").textContent =
      count +
      (count === 1 ? " matching workspace" : " matching workspaces") +
      (missing ? " · " + missing + " unavailable" : "");
  }
  const buckets = new Map();
  for (const r of result) {
    const k = groupKey(r);
    if (!buckets.has(k)) buckets.set(k, []);
    buckets.get(k).push(r);
  }
  groups = [...buckets.values()];
  const canGroup =
    groups.some((g) => g.length > 1) &&
    (groups.length > 1 || result.length > 20);
  useGroups = grouped && canGroup;
  $("#mode").hidden = !canGroup;
  $("#clear").hidden = !env && !type && !rg;
  $("#filters").hidden = !canGroup && !$("#filters select");
  display = useGroups ? groups : result;
  page = 0;
  openId = -1;
  draw();
  $("#grid").scrollTop = 0;
}
let feedback;
function toast(text) {
  clearTimeout(feedback);
  $("#toast").textContent = text;
  feedback = setTimeout(() => ($("#toast").textContent = ""), 2200);
}
async function copyCommand(id) {
  const { cmd, name } = list[id];
  if (!cmd) return;
  try {
    await navigator.clipboard.writeText(cmd);
  } catch {
    let copied = false;
    function write(event) {
      if (!event.clipboardData) return;
      event.preventDefault();
      event.clipboardData.setData("text/plain", cmd);
      copied = true;
    }
    document.addEventListener("copy", write, { once: true });
    try {
      document.execCommand("copy");
    } catch {
    } finally {
      document.removeEventListener("copy", write);
    }
    if (!copied)
      return toast("Copy failed. Allow clipboard access and retry.");
  }
  toast(name + " · Command copied");
}
let jsonView = false;
function colorJson(text) {
  // Input comes from JSON.stringify. Escape every token before adding markup.
  const tokens =
    /"(?:\\.|[^"\\])*"|true|false|null|-?\d+(?:\.\d+)?(?:e[+-]?\d+)?|[\s,{}\[\]:]+/g;
  return text.replace(tokens, (token, index) => {
    const kind = token.startsWith('"')
      ? text[index + token.length] === ":"
        ? "key"
        : "string"
      : token === "null"
        ? "null"
        : /^(true|false)$/.test(token)
          ? "bool"
          : /^[-0-9]/.test(token)
            ? "number"
            : "";
    return kind
      ? '<span class="json-' + kind + '">' + highlight(token) + "</span>"
      : esc(token);
  });
}
function fieldView(value) {
  if (value === null || typeof value !== "object") return highlight(value);
  const entries = Object.entries(value);
  if (!entries.length) return JSON.stringify(value);
  if (Array.isArray(value) && value.every((x) => typeof x !== "object"))
    return value.map(highlight).join("<br>");
  return entries
    .map(([key, x]) => {
      if (x && typeof x === "object" && !Array.isArray(x))
        return (
          "<details " +
          (entries.length <= 3 || query() ? "open" : "") +
          "><summary>" +
          highlight(key) +
          "</summary>" +
          fieldView(x) +
          "</details>"
        );
      return (
        '<div class="pair"><span>' +
        highlight(key) +
        "</span><div>" +
        fieldView(x) +
        "</div></div>"
      );
    })
    .join("");
}
function outputDetail(r, value, text) {
  if (!r.view) return stateNote(r) + "Value hidden from this dashboard.";
  const structured = value !== null && typeof value === "object";
  const controls = structured
    ? ["Fields", "JSON"]
        .map(
          (label, i) =>
            '<button aria-pressed="' +
            (jsonView === Boolean(i)) +
            '" onclick="jsonView=' +
            Boolean(i) +
            ';draw()">' +
            label +
            "</button>",
        )
        .join("")
    : "";
  return (
    '<div class="output-tools">' +
    controls +
    stateNote(r) +
    "</div>" +
    (r.view.partial
      ? "<small>Some fields are hidden. Copy the command to retrieve the full output locally.</small>"
      : "") +
    (structured && !jsonView
      ? '<div class="outval fields">' + fieldView(value) + "</div>"
      : '<pre class="outval">' +
        (structured ? colorJson(text) : highlight(text)) +
        "</pre>")
  );
}
function outputRow(r) {
  const v = r.view?.data;
  const isObject = v !== null && typeof v === "object";
  const prettyValue = !r.view
    ? ""
    : isObject
      ? JSON.stringify(v, null, 2)
      : String(v);
  const match =
    query() && prettyValue.toLowerCase().indexOf(query().toLowerCase());
  const preview =
    typeof match === "number" && match >= 0
      ? prettyValue
          .slice(Math.max(0, match - 30), match + 60)
          .replace(/[{}"]/g, "")
          .trim()
      : !r.view
        ? ""
        : isObject
          ? Object.keys(v).length +
            (Object.keys(v).length === 1 ? " item" : " items") +
            (Object.keys(v).length
              ? " · " + Object.keys(v).slice(0, 3).join(" · ")
              : "")
          : String(v).slice(0, 150);
  return (
    '<tr data-id="' +
    r.id +
    '" tabindex="0" onclick="toggleRow(this)" onkeydown="if(event.target===this&&event.key===&quot;Enter&quot;)toggleRow(this)"><td title="' +
    esc(r.name) +
    '">' +
    (openId === r.id ? "▾ " : "▸ ") +
    highlight(r.name) +
    (r.view
      ? '<span class="preview">' + highlight(preview) + "</span>"
      : "") +
    "</td><td>" +
    esc(tab === 3 ? r.t : r.fields[1]) +
    "</td><td>" +
    esc(r.fields[2]) +
    '</td><td><span class="chip ' +
    r.env +
    '">' +
    r.env.toUpperCase() +
    '</span></td><td><span class="chip ' +
    (!r.view || r.view.partial ? "warn" : "safe") +
    '">' +
    r.fields[4] +
    "</span></td><td>" +
    (r.cmd
      ? '<button class="copy" aria-label="Copy ' +
        esc(r.name) +
        ' command" title="Copy output command" onclick="event.stopPropagation();copyCommand(' +
        r.id +
        ')"><svg width="14" height="14" fill="none" stroke="currentColor" viewBox="0 0 16 16"><rect x="5" y="5" width="9" height="9" rx="1.5"/><path d="M10 3V2H2v8h1"/></svg>Copy</button>'
      : "Unavailable") +
    "</td></tr>" +
    (openId === r.id
      ? '<tr><td class="detail" colspan="6">' +
        outputDetail(r, v, prettyValue) +
        "</td></tr>"
      : "")
  );
}
// Build both directions once, on first use. Row offsets are local to a state.
let graphReady = false;
function indexDependencies() {
  const resources = [];
  for (const r of list) {
    if (!r.info) continue;
    if (r.group.count > 1) (r.group.members ??= []).push(r);
    resources[r.graphIndex] = r;
  }
  function link(from, to, kind) {
    (from.up ??= []).push({ node: to, kind });
    (to.down ??= []).push({ node: from, kind });
  }
  for (const r of list) {
    if (!r.info) continue;
    for (const index of r.info.deps || [])
      link(r.group, list[r.offset + index].group, "State");
    for (const index of r.info.idDeps || [])
      link(r, resources[index], "ID");
  }
  graphReady = true;
}
function neighbors(r, dir, blockOnly = false) {
  const links = new Map();
  for (const edge of r.group[dir] || []) {
    const g = edge.node;
    if (showInternal || g.first.k !== 2)
      links.set(g.count > 1 ? g : g.first, {
        node: g.first,
        kind: edge.kind,
        block: g.count > 1,
      });
  }
  if (!blockOnly)
    for (const edge of r[dir] || []) {
      const target = edge.node;
      if (!showInternal && target.k === 2) continue;
      links.set(target, {
        node: target,
        kind: links.get(target)?.kind === "State" ? "State + ID" : "ID",
      });
    }
  return Array.from(links.values());
}
function graphLabel(r) {
  const i = r.info;
  const name =
    r.name || (!i.subnet && !i.priority && i.nsg) || "";
  const title = [name, i.target].filter(Boolean).join(" → ");
  const detail =
    i.subnet
      ? [i.nsg && "NSG " + i.nsg, i.vnet && "VNet " + i.vnet]
          .filter(Boolean)
          .join(" · ")
      : i.priority
        ? [ruleLine(r), i.nsg].filter(Boolean).join(" · ")
        : r.rg;
  return { title, detail };
}

function mountGraph(section, root, state) {
  const scroll = section.querySelector(".graph-scroll");
  const scene = scroll.firstElementChild;
  const canvas = section.querySelector("canvas");
  const nodes = new Map();
  const edges = new Map();
  const width = 264,
    columnGap = 86,
    rowGap = 16,
    padding = 24;
  scene.style.setProperty("--graph-node-width", width + "px");
  const rootKey = "r" + root.id;
  const start = { key: rootKey, resource: root, level: 0, block: false };
  const pages = state.pages ??= new Map();
  const tools = section.querySelector(".graph-tools");
  let zoom = 1,
    panX = 0,
    panY = 0,
    bounds,
    frame = 0;
  const pageSize = 4;

  function branch(node, direction) {
    const key = node.key + "/" + direction;
    if (!pages.has(key))
      pages.set(key, {
        links: neighbors(node.resource, direction, node.block),
        shown: 0,
      });
    return pages.get(key);
  }

  // Only traverse branches reachable from the current resource. A shared
  // node survives while any open branch still reaches it.
  function visibleGraph() {
    nodes.clear();
    edges.clear();
    nodes.set(rootKey, start);
    for (const node of nodes.values()) {
      for (const direction of ["up", "down"]) {
        const page = pages.get(node.key + "/" + direction);
        if (!page?.shown) continue;
        for (const { node: resource, block, kind } of page.links.slice(
          0,
          page.shown,
        )) {
          const key = (block ? "b" : "r") + resource.id;
          if (key === node.key) continue;
          if (!nodes.has(key))
            nodes.set(key, {
              key,
              resource,
              block,
              level: !block && !node.block &&
                resource.info.tree != null && resource.info.tree === node.resource.info.tree
                ? node.level + resource.info.depth - node.resource.info.depth
                : node.level + (direction === "up" ? -1 : 1),
            });
          const other = nodes.get(key);
          const [from, to] =
            direction === "up" ? [other, node] : [node, other];
          const edgeKey = from.key + "/" + to.key;
          edges.set(edgeKey, {
            from,
            to,
            state: kind !== "ID" || edges.get(edgeKey)?.state,
          });
        }
      }
    }
  }

  function paint() {
    state.viewport = {zoom, panX, panY};
    cancelAnimationFrame(frame);
    scene.style.transform =
      "translate(" + panX + "px," + panY + "px) scale(" + zoom + ")";
    frame = requestAnimationFrame(drawWires);
  }

  function zoomAt(
    next,
    x = scroll.clientWidth / 2,
    y = scroll.clientHeight / 2,
  ) {
    next = Math.min(2, Math.max(Math.min(0.25, fitScale()), next));
    panX = x - ((x - panX) * next) / zoom;
    panY = y - ((y - panY) * next) / zoom;
    zoom = next;
    tools.querySelector("output").value = Math.round(zoom * 100) + "%";
    paint();
  }

  function fitScale() {
    return Math.min(
      1,
      scroll.clientWidth / (bounds.right - bounds.left + 2 * padding),
      scroll.clientHeight / (bounds.bottom - bounds.top + 2 * padding),
    );
  }

  function center(fit = false) {
    zoomAt(fit ? fitScale() : 1);
    const x = fit ? (bounds.left + bounds.right) / 2 : start.x + width / 2;
    const y = fit
      ? (bounds.top + bounds.bottom) / 2
      : start.y + start.height / 2;
    panX = scroll.clientWidth / 2 - x * zoom;
    panY = scroll.clientHeight / 2 - y * zoom;
    paint();
  }

  function drawWires() {
    const viewWidth = scroll.clientWidth,
      viewHeight = scroll.clientHeight;
    const scale = window.devicePixelRatio || 1;
    const pixelWidth = Math.round(viewWidth * scale);
    const pixelHeight = Math.round(viewHeight * scale);
    if (canvas.width !== pixelWidth || canvas.height !== pixelHeight) {
      canvas.width = pixelWidth;
      canvas.height = pixelHeight;
      canvas.style.width = viewWidth + "px";
      canvas.style.height = viewHeight + "px";
    }
    const ctx = canvas.getContext("2d");
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    ctx.clearRect(0, 0, canvas.width, canvas.height);
    ctx.setTransform(
      scale * zoom,
      0,
      0,
      scale * zoom,
      scale * panX,
      scale * panY,
    );
    for (const { from, to, state } of edges.values()) {
      const forward = to.level > from.level;
      const x = from.x + (forward ? width : 0);
      const end = to.x + (forward ? 0 : width);
      const y = from.y + from.height / 2,
        endY = to.y + to.height / 2;
      // Route backward and same-column edges through the gutter.
      const bend = forward ? (end - x) / 2 : 24;
      ctx.strokeStyle = ctx.fillStyle = state ? "#55759f" : "#98663e";
      ctx.lineWidth = 1.5;
      ctx.setLineDash(state ? [] : [5, 4]);
      ctx.beginPath();
      ctx.moveTo(x, y);
      if (from.level === to.level) {
        ctx.moveTo(from.x, y);
        ctx.bezierCurveTo(from.x - 30, y, to.x - 30, endY, to.x, endY);
      } else {
        const sign = forward ? 1 : -1;
        ctx.bezierCurveTo(
          x + sign * bend,
          y,
          end - sign * bend,
          endY,
          end,
          endY,
        );
      }
      const tip = from.level === to.level ? to.x : end;
      const tail = tip + (!forward && from.level !== to.level ? 7 : -7);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(tip, endY);
      ctx.lineTo(tail, endY - 4);
      ctx.lineTo(tail, endY + 4);
      ctx.fill();
    }
  }

  function layout(anchor = start) {
    const previousX = anchor.x,
      previousCenter = anchor.y + anchor.height / 2;
    visibleGraph();
    scene.innerHTML = Array.from(nodes.values(), (node) => {
      const { resource: r, block, level, key } = node;
      const central = key === rootKey;
      const { title, detail } = graphLabel(r);
      const type = r.fields[1];
      const scope = [
        r.path,
        r.env.toUpperCase(),
        stale(r) && "Last snapshot",
      ]
        .filter(Boolean)
        .join(" · ");
      const members = block ? r.group.members : null;
      const labels = members
        ? members
            .slice(0, 3)
            .map((member) => graphLabel(member).title)
            .filter(Boolean)
        : [];
      const headline = labels[0] || title || type;
      const preview = labels
        .slice(1)
        .map(
          (label) =>
            '<small class="graph-preview" title="' +
            esc(label) +
            '">' +
            highlight(label) +
            "</small>",
        )
        .join("");
      const instanceButton = members
        ? '<button class="graph-members" data-members="' +
          key +
          '" aria-haspopup="dialog" title="' +
          esc(type + " · " + scope) +
          '">' +
          members.length +
          " instances</button>"
        : "";
      const controls = ["up", "down"]
        .map((direction) => {
          const outward =
            central || direction === (level < 0 ? "up" : "down");
          const page = outward
            ? branch(node, direction)
            : pages.get(key + "/" + direction);
          if (!page?.links.length || (!outward && !page.shown)) return "";
          const arrow = direction === "up" ? "←" : "→";
          const side = direction === "up" ? "dependencies" : "consumers";
          const button = (action, label, text) =>
            '<button data-key="' +
            key +
            '" data-dir="' +
            direction +
            '" data-action="' +
            action +
            '" aria-label="' +
            esc(
              label + " " + side + " for " + (block ? type : title || type),
            ) +
            '" title="' +
            esc(label + " " + side) +
            '">' +
            text +
            "</button>";
          const remaining = page.links.length - page.shown;
          return page.shown
            ? button("collapse", "Collapse", arrow + " −") +
                (remaining
                  ? button("more", "Show more", "+" + remaining)
                  : "")
            : button("more", "Expand", arrow + " +" + remaining);
        })
        .join(" ");
      const address = block ? r.block : resourceAddress(r);
      return (
        '<div class="graph-node' +
        (central ? " center" : "") +
        '" data-node="' +
        key +
        '" title="' +
        esc(
          [
            block ? type : title || type,
            detail,
            scope,
            "Terraform " + address,
          ]
            .filter(Boolean)
            .join(" · "),
        ) +
        '">' +
        (central || block ? `<strong>${highlight(headline)}</strong>` : resourceButton(r, headline)) +
        (block
          ? preview
          : "<small>" + highlight(detail || type) + "</small>") +
        '<small class="graph-scope">' +
        esc(scope) +
        "</small>" +
        (instanceButton || controls
          ? '<div class="graph-node-actions">' +
            instanceButton +
            controls +
            "</div>"
          : "") +
        "</div>"
      );
    }).join("");

    // Read intrinsic card heights in one pass before assigning positions.
    const columns = new Map();
    for (const card of scene.children) {
      const node = nodes.get(card.dataset.node);
      node.height = card.offsetHeight;
      if (!columns.has(node.level)) columns.set(node.level, []);
      columns.get(node.level).push({ node, card });
    }
    bounds = { left: 0, right: width, top: 0, bottom: 0 };
    for (const [level, column] of columns) {
      const total =
        column.reduce((sum, { node }) => sum + node.height, 0) +
        (column.length - 1) * rowGap;
      const x = level * (width + columnGap);
      let y = -total / 2;
      bounds.left = Math.min(bounds.left, x - 30);
      bounds.right = Math.max(bounds.right, x + width);
      bounds.top = Math.min(bounds.top, y);
      bounds.bottom = Math.max(bounds.bottom, y + total);
      for (const { node, card } of column) {
        node.x = x;
        node.y = y;
        card.style.left = x + "px";
        card.style.top = y + "px";
        y += node.height + rowGap;
      }
    }
    const nextAnchor = nodes.get(anchor.key);
    if (nextAnchor && previousX !== undefined) {
      panX += (previousX - nextAnchor.x) * zoom;
      panY +=
        (previousCenter - nextAnchor.y - nextAnchor.height / 2) * zoom;
    }
    paint();
  }

  if (state.viewport) {
    ({zoom, panX, panY} = state.viewport);
    tools.querySelector("output").value = Math.round(zoom * 100) + "%";
    layout();
  } else {
    for (const direction of ["up", "down"]) {
      const page = branch(start, direction);
      page.shown = Math.min(pageSize, page.links.length);
    }
    layout();
    center(true);
  }

  const dialog = section.querySelector(".graph-instances");
  scene.addEventListener("click", (event) => {
    const button = event.target.closest("button[data-members]");
    if (!button) return;
    const r = nodes.get(button.dataset.members).resource;
    dialog.querySelector("h2").textContent =
      r.fields[1] + " · " + r.group.count + " instances";
    dialog.querySelector("p").textContent =
      r.path + " · " + r.env.toUpperCase();
    dialog.querySelector("ul").innerHTML = r.group.members
      .map(member => `<li>${resourceButton(member)}</li>`)
      .join("");
    dialog.showModal();
  });
  scene.addEventListener("click", (event) => {
    const button = event.target.closest("button[data-key]");
    if (!button) return;
    const { key, dir, action } = button.dataset;
    const node = nodes.get(key);
    const page = branch(node, dir);
    page.shown =
      action === "collapse"
        ? 0
        : Math.min(page.shown + pageSize, page.links.length);
    layout(node);
    const selector = '[data-key="' + key + '"][data-dir="' + dir + '"]';
    (
      scene.querySelector(selector + '[data-action="' + action + '"]') ||
      scene.querySelector(selector) ||
      scroll
    ).focus({ preventScroll: true });
  });
  tools.addEventListener("click", (event) => {
    const action = event.target.closest("button")?.dataset.view;
    if (action === "in" || action === "out")
      zoomAt(zoom * (action === "in" ? 1.25 : 0.8));
    if (action === "fit" || action === "center") center(action === "fit");
  });
  scroll.addEventListener(
    "wheel",
    (event) => {
      if (!event.ctrlKey && !event.metaKey) return;
      event.preventDefault();
      const rect = scroll.getBoundingClientRect();
      zoomAt(
        zoom * Math.exp(-event.deltaY * 0.008),
        event.clientX - rect.left,
        event.clientY - rect.top,
      );
    },
    { passive: false },
  );
  let drag;
  scroll.addEventListener("pointerdown", (event) => {
    if (
      !event.isPrimary ||
      event.button !== 0 ||
      event.target.closest("button[data-action]")
    )
      return;
    drag = {
      id: event.pointerId,
      x: event.clientX - panX,
      y: event.clientY - panY,
    };
    if (!event.target.closest("button")) scroll.setPointerCapture(event.pointerId);
  });
  scroll.addEventListener("pointermove", (event) => {
    if (event.pointerId !== drag?.id || !(event.buttons & 1)) return;
    if (!scroll.hasPointerCapture(event.pointerId)) {
      if (Math.hypot(event.clientX - drag.x - panX, event.clientY - drag.y - panY) < 5) return;
      scroll.setPointerCapture(event.pointerId);
    }
    scroll.classList.add("dragging");
    panX = event.clientX - drag.x;
    panY = event.clientY - drag.y;
    paint();
  });
  scroll.addEventListener("pointerup", () => { drag = undefined; });
  scroll.addEventListener("lostpointercapture", (event) => {
    if (event.target !== scroll) return;
    drag = undefined;
    scroll.classList.remove("dragging");
  });
  scroll.addEventListener("keydown", (event) => {
    if (event.target !== scroll) return;
    const offset = {
      ArrowLeft: [48, 0],
      ArrowRight: [-48, 0],
      ArrowUp: [0, 48],
      ArrowDown: [0, -48],
    }[event.key];
    if (!offset) return;
    event.preventDefault();
    panX += offset[0];
    panY += offset[1];
    paint();
  });
  graphObserver = new ResizeObserver(paint);
  graphObserver.observe(scroll);
}
function row(r) {
  if (r.k === 3) return outputRow(r);
  const i = r.info;
  const summary = [
    i.subnet
      ? "→ " + i.nsg
      : i.priority
        ? ruleLine(r)
        : i.nsg
          ? relatedRules(r).length + " linked rules"
          : "",
    evidence(r),
    r.taint || stale(r) ? status(r) : "",
  ]
    .filter(Boolean)
    .join("　");
  const cells = r.fields
    .map((v, j) => {
      let content = highlight(v || "—");
      if (j === 3)
        content =
          '<span class="chip ' +
          r.env +
          '">' +
          r.env.toUpperCase() +
          "</span>";
      if (!j && !r.name)
        content = '<span class="muted">↳ ' + content + "</span>";
      if (!j && (summary || stale(r) || r.taint))
        content += '<span class="minor">' + highlight(summary) + "</span>";
      return (
        '<td class="' +
        (i.nsg && [0, 1, 4].includes(j) ? "network" : "") +
        '" title="' +
        esc(j === 1 ? r.t : v) +
        '">' +
        content +
        "</td>"
      );
    })
    .join("");
  const line =
    '<tr tabindex="0" data-id="' +
    r.id +
    '" class="' +
    (r.id === openId ? "open" : "") +
    '" onclick="toggleRow(this)" onkeydown="if(event.key===&quot;Enter&quot;)toggleRow(this)">' +
    cells +
    "</tr>";
  if (openId !== r.id) return line;
  return line + '<tr><td class="detail" colspan="6"><div class="inspector" tabindex="-1" role="region" aria-label="Resource details"></div></td></tr>';
}

const graphMarkup = `<section class="deps"><div class="graph-heading"><div class="graph-legend" aria-label="Arrows point to consumers"><span>Explicit · Terraform State</span><span class="id-edge">Inferred · ID match</span></div><div class="graph-tools" aria-label="Graph view controls"><button data-view="out" aria-label="Zoom out">−</button><output aria-label="Zoom level">100%</output><button data-view="in" aria-label="Zoom in">+</button><button data-view="fit">Fit</button><button data-view="center">Center</button></div></div><div class="graph-frame"><canvas class="graph-wires" aria-hidden="true"></canvas><div class="graph-scroll" tabindex="0" aria-label="Resource dependency graph"><div></div></div></div><dialog class="graph-instances" aria-labelledby="graph-instance-title"><header><h2 id="graph-instance-title"></h2><form method="dialog"><button aria-label="Close instance list">Close</button></form></header><p></p><ul></ul></dialog></section>`;

function resourceAddress(r) {
  return r.info.address || r.block + (r.info.instance ? " #" + r.info.instance.slice(0, 8) : "");
}

function resourceButton(r, headline) {
  const label = headline || graphLabel(r).title || r.fields[1];
  return `<button type="button" data-resource="${r.id}">
    <strong>${highlight(label)}</strong>
    ${headline ? "" : `<small>${esc(resourceAddress(r))}</small>`}</button>`;
}

function relationList(title, links) {
  const items = links.map(({node: r, kind, block}) => {
    const label = kind === "ID" ? "Inferred · ID match" :
      kind === "State" ? "Explicit · State" : "Explicit + ID match";
    const scope = [r.path, r.env.toUpperCase(), stale(r) && "Last snapshot"].filter(Boolean).join(" · ");
    const body = block
      ? `<details><summary>${esc(r.block)} · ${r.group.count} instances</summary>${r.group.members.map(member => resourceButton(member)).join("")}</details>`
      : resourceButton(r);
    return `<div class="relation"><div><span class="source ${kind === "ID" ? "inferred" : ""}">${label}</span>${esc(scope)}</div>${body}</div>`;
  });
  const more = items.length > 3
    ? `<details class="more-links"><summary>${items.length - 3} more</summary>${items.slice(3).join("")}</details>` : "";
  return `<section><h4>${title} <span>${items.length}</span></h4>${items.slice(0, 3).join("") || "<small>No visible links</small>"}${more}</section>`;
}

// Follow direct links without changing the search, filters or selected table row.
function inspect(panel, root) {
  if (!graphReady) indexDependencies();
  const trail = [{resource: root, view: "graph"}];
  function show() {
    graphObserver?.disconnect();
    const current = trail.at(-1);
    const r = current.resource;
    const up = neighbors(r, "up"), down = neighbors(r, "down");
    const fields = [r.name, r.t, r.path, r.env.toUpperCase(), r.rg, r.loc]
      .map((value, i) => value ? `<div><dt>${i === 0 ? "Name" : cols[i]}</dt><dd>${highlight(value)}</dd></div>` : "").join("");
    panel.innerHTML = `
      <div class="detail-title">${trail.length > 1 ? '<button data-back>← Back</button>' : ""}
        <strong>Resource details</strong>${stateNote(r)}</div>
      <code>${highlight(resourceAddress(r))}</code>
      <dl>${fields}</dl>
      ${r.info.ambiguous ? "<small>Ambiguous resource IDs · " + Number(r.info.ambiguous) + "</small>" : ""}
      ${up.length || down.length ? `
        <div class="relation-bar">
          <div role="group" aria-label="Dependency view">
            <button data-mode="graph">Graph</button>
            <button data-mode="list">List</button>
          </div>
          <span>Depends on ${up.length}　→　Current resource　→　Used by ${down.length}</span>
        </div>
        ${graphMarkup}
        <div class="relations"></div>` : "<small>No visible dependencies or consumers</small>"}
      ${networkDetails(r)}`;
    const graph = panel.querySelector(".deps");
    if (!graph) return;
    const relations = panel.querySelector(".relations");
    const modes = panel.querySelectorAll("[data-mode]");
    function switchView(mode) {
      current.view = mode;
      for (const button of modes)
        button.setAttribute("aria-pressed", String(button.dataset.mode === mode));
      graph.hidden = mode !== "graph";
      relations.hidden = !graph.hidden;
      if (!graph.hidden && !graph.querySelector(".graph-node")) mountGraph(graph, r, current);
      if (!relations.hidden && !relations.childElementCount)
        relations.innerHTML = relationList("Depends on", up) + relationList("Used by", down);
    }
    for (const button of modes) button.onclick = () => switchView(button.dataset.mode);
    switchView(current.view);
  }
  panel.onclick = event => {
    const button = event.target.closest("[data-resource], [data-back]");
    if (!button) return;
    if (button.hasAttribute("data-back")) trail.pop();
    else {
      button.closest("dialog")?.close();
      const resource = list[Number(button.dataset.resource)];
      if (resource === trail.at(-1).resource) return;
      trail.push({resource, view: trail.at(-1).view});
    }
    show();
    panel.focus({preventScroll: true});
    panel.scrollIntoView({block: "start", inline: "nearest"});
  };
  show();
}

function expand(n, more = false) {
  const g = groups[n],
    k = groupKey(g[0]);
  if (more) limits[k] = (limits[k] || 20) + 20;
  else if (opened.has(k)) opened.delete(k);
  else opened.add(k);
  draw();
}
function groupRows(g, n) {
  if (g.length === 1) return row(g[0]);
  const r = g[0],
    key = groupKey(r),
    expanded = opened.has(key),
    limit = limits[key] || 20;
  const label = r.k === 3 ? "Output · " + r.name : pretty(r.t);
  const summary = envNames
    .map((e) => [e, g.filter((x) => x.env === e).length])
    .filter((x) => x[1])
    .map(([e, count]) => e.toUpperCase() + " " + count)
    .join("　");
  const stacks = [...new Set(g.map((x) => x.fields[2]))];
  const ns = new Set(g.map((x) => x.info?.nsg));
  const description = byWorkspace
    ? r.path
    : ns.size === 1 && r.info?.nsg
      ? r.info.nsg
      : stacks.length <= 3
        ? stacks.join(" · ")
        : stacks.length + " stacks";
  const head =
    '<tr class="groupRow"><td colspan="6"><button aria-expanded="' +
    expanded +
    '" onclick="expand(' +
    n +
    ')"><span>' +
    (expanded ? "▾" : "▸") +
    "</span><b>" +
    highlight(label) +
    "</b><em>" +
    g.length +
    '</em><span class="summary">' +
    highlight(description) +
    "</span><small>" +
    summary +
    "</small></button></td></tr>";
  if (!expanded) return head;
  const sorted =
    r.info?.priority && sort < 0
      ? [...g].sort((a, b) => a.info.priority - b.info.priority)
      : g;
  return (
    head +
    sorted.slice(0, limit).map(row).join("") +
    (g.length > limit
      ? '<tr><td colspan="6"><button onclick="expand(' +
        n +
        ',true)">Show ' +
        Math.min(20, g.length - limit) +
        " more · " +
        (g.length - limit) +
        " remaining</button></td></tr>"
      : "")
  );
}
function save() {
  pageState.write({
    path,
        tab,
        env,
        type,
        rg,
        sort,
        dir,
        page,
        showInternal,
        grouped,
        opened: [...opened],
        reviewsOpen: $("#reviews").open,
        runsOpen: $("#runs").open,
        expandedRuns: [...document.querySelectorAll("#runs details[open]")].map(r => r.dataset.key),
        limits,
        query: query(),
        previous,
        selected: stable(list[openId]),
        top: $("#grid").scrollTop,
        scroll: window.scrollY,
  });
}
function restore() {
  const s = pageState.read();
  if (!s || (s.path && !db[s.path])) return render();
  ({
    path,
    tab,
    env,
    type,
    rg,
    sort,
    dir,
    showInternal,
    grouped,
    limits,
    previous,
  } = s);
  opened = new Set(s.opened);
  $("#internal").setAttribute("aria-checked", String(showInternal));
  $("#find").value = s.query;
  render();
  $("#reviews").open = !!s.reviewsOpen;
  $("#runs").open = !!s.runsOpen;
  const expanded = new Set(s.expandedRuns);
  document.querySelectorAll("#runs details").forEach(r => r.open = expanded.has(r.dataset.key));
  page = Math.max(
    0,
    Math.min(s.page, Math.ceil(display.length / size) - 1),
  );
  openId = s.selected
    ? (result.find((r) => stable(r) === s.selected)?.id ?? -1)
    : -1;
  draw();
  $("#grid").scrollTop = s.top;
  window.scrollTo(0, s.scroll);
}
window.addEventListener("pagehide", save);
let graphObserver;
function draw() {
  graphObserver?.disconnect();
  const headers =
    tab === 3
      ? ["Output name", "Type", "Stack", "Env", "Visibility", "Action"]
      : result.some((r) => r.k === 3)
        ? [
            "Name / block",
            "Type",
            "Stack",
            "Env",
            "Resource group / Visibility",
            "Region / Action",
          ]
        : cols;
  $("thead").innerHTML =
    "<tr>" +
    headers
      .map((c, i) =>
        tab === 3 && i === 5
          ? "<th>Action</th>"
          : '<th onclick="dir=sort===' +
            i +
            "?-dir:1;sort=" +
            i +
            ';render()">' +
            c +
            (sort === i ? (dir > 0 ? " ↑" : " ↓") : "") +
            "</th>",
      )
      .join("") +
    "</tr>";
  $("tbody").innerHTML =
    display
      .slice(page * size, (page + 1) * size)
      .map((entry, i) =>
        useGroups ? groupRows(entry, page * size + i) : row(entry),
      )
      .join("") ||
    ((path
      ? Object.values(db[path])
      : Object.values(db).flatMap(Object.values)
    ).some(Boolean)
      ? '<tr><td colspan="6">No matches. Clear the search or reset the filters.</td></tr>'
      : '<tr><td colspan="6" class="detail">No local state available. Run the dashboard again when this checkout has local state files.</td></tr>');
  const panel = $("tbody .inspector");
  if (panel) inspect(panel, list[openId]);
  $("footer").hidden = display.length <= size;
  $("footer").innerHTML =
    (display.length ? page * size + 1 : 0) +
    " – " +
    Math.min(display.length, (page + 1) * size) +
    " / " +
    display.length +
    (useGroups ? " groups · " + result.length + " records" : " records") +
    '<span class="right">' +
    (tab === 3
      ? "Expand to view · Copy gets the command"
      : "Select a group or row for details") +
    "</span><button " +
    (!page ? "disabled" : "") +
    ' onclick="flip(-1)">Previous</button><button ' +
    ((page + 1) * size >= display.length ? "disabled" : "") +
    ' onclick="flip(1)">Next</button>';
}
function flip(d) {
  page += d;
  openId = -1;
  draw();
  $("#grid").scrollTop = 0;
}
function toggleRow(tr) {
  openId = +tr.dataset.id === openId ? -1 : +tr.dataset.id;
  draw();
}
restore();
if (location.hash === "#reviews" && performance.getEntriesByType("navigation")[0]?.type !== "reload")
  $("#reviews").open = true;
