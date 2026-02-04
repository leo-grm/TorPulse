const chartBw = echarts.init(document.getElementById("chartBw"));
const chartConns = echarts.init(document.getElementById("chartConns"));
const topSelect = document.getElementById("topSelect");
const viewSelect = document.getElementById("viewSelect");
const relaysContainer = document.getElementById("relaysContainer");
const summaryEl = document.getElementById("summary");
const lastRefreshEl = document.getElementById("lastRefresh");

function fmtBps(x) {
  if (x == null) return "—";
  const units = ["B/s","KB/s","MB/s","GB/s"];
  let v = x, i = 0;
  while (v >= 1024 && i < units.length - 1) { v /= 1024; i++; }
  return `${v.toFixed(1)} ${units[i]}`;
}

function fmtBytes(x) {
  if (x == null) return "—";
  const units = ["B","KB","MB","GB","TB","PB"];
  let v = x, i = 0;
  while (v >= 1024 && i < units.length - 1) { v /= 1024; i++; }
  return `${v.toFixed(2)} ${units[i]}`;
}

function fmtAge(ms) {
  const s = Math.max(0, Math.floor(ms/1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s/60);
  if (m < 60) return `${m}m`;
  const h = Math.floor(m/60);
  return `${h}h`;
}

function statusColor(lastSeenMs) {
  if (lastSeenMs < 20000) return "#2ecc71"; // online < 20s
  if (lastSeenMs < 120000) return "#f1c40f"; // degraded < 2m
  return "#e74c3c"; // offline
}

function buildStackedSeries(seriesByRelay, relayMeta, nameFn) {
  const s = [];
  for (const rid of Object.keys(seriesByRelay)) {
    const meta = relayMeta.get(rid);
    const label = nameFn(meta, rid);
    s.push({
      name: label,
      type: "line",
      stack: "total",
      showSymbol: false,
      connectNulls: false, //sinon ca relie les trous !!

      areaStyle: {},
      emphasis: { focus: "series" },
      data: seriesByRelay[rid]
    });
  }
  return s;
}

function renderBw(timestamps, bwOutByRelay, relayMeta) {
  chartBw.setOption({
    tooltip: { trigger: "axis" },
    legend: { type: "scroll" },
    xAxis: {
      type: "category",
      data: timestamps.map(ts => new Date(ts*1000).toLocaleString())
    },
    yAxis: { type: "value" },
    series: buildStackedSeries(bwOutByRelay, relayMeta, (m,rid) => m ? m.name : rid)
  }, true);
}

function renderConns(timestamps, connsByRelay, relayMeta) {
  chartConns.setOption({
    tooltip: { trigger: "axis" },
    legend: { type: "scroll" },
    xAxis: {
      type: "category",
      data: timestamps.map(ts => new Date(ts*1000).toLocaleString())
    },
    yAxis: { type: "value" },
    series: buildStackedSeries(connsByRelay, relayMeta, (m,rid) => m ? m.name : rid)
  }, true);
}

function renderRelays(latest, serverTimeMs) {
  const now = serverTimeMs;

  // summary
  let online = 0;
  for (const r of latest) {
    const age = now - r.last_seen_unix_ms;
    if (age < 20000) online++;
  }
  summaryEl.textContent = `${online} online / ${latest.length} total`;
  lastRefreshEl.textContent = `refresh: ${new Date(now).toLocaleTimeString()}`;

  const view = viewSelect.value;

  if (view === "table") {
    const rows = latest.map(r => {
      const age = now - r.last_seen_unix_ms;
      const dot = `<span class="statusDot" style="background:${statusColor(age)}"></span>`;
      const role = r.exit ? "Exit" : "Non-exit";
      return `<tr>
        <td>${dot}${r.name}</td>
        <td>${role}</td>
        <td>${fmtBps(r.bps_instant_out)} out</td>
        <td>${r.conns_opened}</td>
        <td>${r.cpu_pct.toFixed(1)}%</td>
        <td>${fmtBytes(r.mem_rss_bytes)}</td>
        <td>${fmtBytes(r.bytes_written_total)} out</td>
        <td>${fmtAge(r.tor_uptime_sec*1000)}</td>
        <td>${r.tor_version || "—"}</td>
        <td>${fmtAge(age)}</td>
      </tr>`;
    }).join("");

    relaysContainer.innerHTML = `
      <table>
        <thead>
          <tr>
            <th>Relais</th><th>Role</th><th>BW</th><th>Conns</th>
            <th>CPU</th><th>Mem</th><th>Total</th><th>Uptime</th><th>Tor</th><th>Last seen</th>
          </tr>
        </thead>
        <tbody>${rows}</tbody>
      </table>
      <div class="small" style="margin-top:8px;opacity:.7;">Bandepassant affichée = out instant. In/avg viendront ensuite.</div>
    `;
  } else {
    relaysContainer.innerHTML = `<div class="cardGrid">
      ${latest.map(r => {
        const age = now - r.last_seen_unix_ms;
        const dot = `<span class="statusDot" style="background:${statusColor(age)}"></span>`;
        return `<div class="card">
          <div class="cardTitle">
            <div>${dot}<b>${r.name}</b> <span class="small">(${r.exit ? "Exit" : "Non-exit"})</span></div>
            <div class="small">last: ${fmtAge(age)}</div>
          </div>
          <div class="kv">
            <div><span class="small">BW out</span><div>${fmtBps(r.bps_instant_out)}</div></div>
            <div><span class="small">Conns</span><div>${r.conns_opened}</div></div>
            <div><span class="small">CPU</span><div>${r.cpu_pct.toFixed(1)}%</div></div>
            <div><span class="small">Mem</span><div>${fmtBytes(r.mem_rss_bytes)}</div></div>
            <div><span class="small">Total out</span><div>${fmtBytes(r.bytes_written_total)}</div></div>
            <div><span class="small">Uptime</span><div>${fmtAge(r.tor_uptime_sec*1000)}</div></div>
            <div><span class="small">Tor</span><div>${r.tor_version || "—"}</div></div>
          </div>
        </div>`;
      }).join("")}
    </div>`;
  }
}

async function refresh() {
  const top = parseInt(topSelect.value, 10);
  const res = await fetch(`/api/v1/snapshot?top=${top}`);
  const data = await res.json();

  const relayMeta = new Map();
  for (const r of data.latest) relayMeta.set(r.relay_id, r);

  const ts = data.timestamps; // unix seconds bucket
  renderBw(ts, data.series.bandwidth.out_bps, relayMeta);
  renderConns(ts, data.series.connections.opened, relayMeta);
  renderRelays(data.latest, data.server_time_unix_ms);
}

topSelect.addEventListener("change", refresh);
viewSelect.addEventListener("change", refresh);

refresh();
setInterval(refresh, 5000);

window.addEventListener("resize", () => {
  chartBw.resize();
  chartConns.resize();
});
