for (const link of document.querySelectorAll("a.tf-link")) {
  if (link.origin === location.origin) link.search = location.search;
}
// Only compare structured timings. Legacy totals can include confirmation waits.
function runStats(values) {
  const ms = values.filter(Number.isFinite).sort((a,b) => a-b);
  if (ms.length < 2) return "";
  const seconds = n => (n/1000).toFixed(2) + "s";
  const avg = ms.reduce((sum,n) => sum+n, 0) / ms.length;
  return " · Avg " + seconds(avg) + " · P95 " + seconds(ms[Math.ceil(ms.length*.95)-1]) +
    (ms.length === values.length ? "" : " (" + ms.length + " timed)");
}
const pageState = {
  key: "tfgo.v2:" + location.pathname + location.search,
  read() {
    try { return JSON.parse(sessionStorage.getItem(this.key)); } catch {}
  },
  write(value) {
    try { sessionStorage.setItem(this.key, JSON.stringify(value)); } catch {}
  },
};
function remember(rows, render) {
  const checkable = el => el.type === "checkbox" || el.type === "radio";
  const inputs = [...document.querySelectorAll("input,select")];
  const saved = pageState.read();
  const panels = rows.filter(row => row.matches("details"));
  if (saved) {
    inputs.forEach((el, i) => {
      if (checkable(el)) el.checked = saved.filters[i] ?? el.defaultChecked;
      else el.value = saved.filters[i] || "";
    });
    const opened = new Set(saved.opened);
    panels.forEach(row => row.open = opened.has(row.dataset.key));
  }
  render();
  window.addEventListener("pagehide", () => pageState.write({
    filters: inputs.map(el => checkable(el) ? el.checked : el.value),
    opened: panels.filter(row => row.open).map(row => row.dataset.key)
  }));
}
