from __future__ import annotations

import os
import time
from dataclasses import dataclass, field
from collections import deque
from typing import Deque, Dict, Optional, Tuple, Any

import yaml
from fastapi import FastAPI, Header, HTTPException, Request
from fastapi.responses import HTMLResponse
from fastapi.staticfiles import StaticFiles
from fastapi.templating import Jinja2Templates

# RUN DEBUG : docker compose -f docker-compose.dev.yml up --build

# -----------------------------
# Config
# -----------------------------
DEFAULT_RANGE_DAYS = int(os.getenv("TRM_RANGE_DAYS", "7"))
BUCKET_SECONDS = int(os.getenv("TRM_BUCKET_SECONDS", "60"))
MAX_POINTS = int((DEFAULT_RANGE_DAYS * 24 * 60 * 60) / BUCKET_SECONDS)  # 7j @ 60s => 10080

TOKENS_FILE = os.getenv("TRM_TOKENS_FILE", "/config/tokens.yml")
ALLOW_ANY_TOKEN = os.getenv("TRM_ALLOW_ANY_TOKEN", "0") == "1"


def load_tokens(path: str) -> Dict[str, str]:
    """
    Expected YAML:
    tokens:
      RELAY_ID_1: "token1"
      RELAY_ID_2: "token2"
    Returns dict token -> relay_id
    """
    if not os.path.exists(path):
        return {}
    with open(path, "r", encoding="utf-8") as f:
        data = yaml.safe_load(f) or {}
    tokens_map = data.get("tokens", {}) or {}
    token_to_id = {}
    for relay_id, token in tokens_map.items():
        if token:
            token_to_id[str(token)] = str(relay_id)
    return token_to_id


TOKEN_TO_RELAY_ID = load_tokens(TOKENS_FILE)


# -----------------------------
# In-memory state
# -----------------------------
@dataclass
class RelayLatest:
    relay_id: str
    name: str
    exit: bool
    or_port: Optional[int]
    tor_version: str
    tor_uptime_sec: int

    bps_instant_in: float
    bps_instant_out: float
    bps_avg_1m_in: float
    bps_avg_1m_out: float

    bytes_read_total: int
    bytes_written_total: int

    conns_opened: int

    cpu_pct: float
    mem_rss_bytes: int

    last_seen_unix_ms: int


@dataclass
class RelaySeries:
    # Each entry is (bucket_ts_unix, in_bps, out_bps, conns)
    points: Deque[Tuple[int, float, float, int]] = field(default_factory=lambda: deque(maxlen=MAX_POINTS))


LATEST: Dict[str, RelayLatest] = {}
SERIES: Dict[str, RelaySeries] = {}


def now_unix_ms() -> int:
    return int(time.time() * 1000)


def bucket_ts(unix_ms: int) -> int:
    s = unix_ms // 1000
    return int(s - (s % BUCKET_SECONDS))


def auth_relay_id(authorization: Optional[str]) -> Optional[str]:
    if ALLOW_ANY_TOKEN:
        return None  # bypass
    if not authorization or not authorization.startswith("Bearer "):
        raise HTTPException(status_code=401, detail="Missing Bearer token")
    token = authorization.removeprefix("Bearer ").strip()
    relay_id = TOKEN_TO_RELAY_ID.get(token)
    if not relay_id:
        raise HTTPException(status_code=401, detail="Invalid token")
    return relay_id


# -----------------------------
# FastAPI app
# -----------------------------
app = FastAPI(title="Tor Relay Monitor", version="0.1.0")

BASE_DIR = os.path.dirname(os.path.dirname(__file__))
templates = Jinja2Templates(directory=os.path.join(BASE_DIR, "templates"))
app.mount("/static", StaticFiles(directory=os.path.join(BASE_DIR, "static")), name="static")


@app.get("/", response_class=HTMLResponse)
def index(request: Request):
    return templates.TemplateResponse("index.html", {"request": request})
    # templates c'est du Jinja2, juste pour plus tard, mais pas nécéssaire maintenant.

@app.post("/api/v1/push")
async def push(payload: Dict[str, Any], authorization: Optional[str] = Header(default=None)):
    expected_relay_id = auth_relay_id(authorization)

    # Basic schema checks (keep it short)
    relay = payload.get("relay") or {}
    tor = payload.get("tor") or {}
    system = payload.get("system") or {}

    relay_id = str(relay.get("relay_id") or "")
    if not relay_id:
        raise HTTPException(status_code=400, detail="Missing relay.relay_id")

    if expected_relay_id and relay_id != expected_relay_id:
        raise HTTPException(status_code=403, detail="relay_id does not match token")

    name = str(relay.get("name") or relay_id[:12])
    exit_role = bool((relay.get("role") or {}).get("exit", False))
    or_port = relay.get("or_port")

    tor_version = str(tor.get("version") or "")
    tor_uptime_sec = int(tor.get("uptime_sec") or 0)

    bytes_read_total = int(tor.get("bytes_read_total") or 0)
    bytes_written_total = int(tor.get("bytes_written_total") or 0)

    bps_in_instant = float(tor.get("bps_read_instant") or 0.0)
    bps_out_instant = float(tor.get("bps_written_instant") or 0.0)
    bps_in_avg1m = float(tor.get("bps_read_avg_1m") or 0.0)
    bps_out_avg1m = float(tor.get("bps_written_avg_1m") or 0.0)

    conns_opened = int(tor.get("conns_opened_total") or 0)

    cpu_pct = float(system.get("cpu_pct") or 0.0)
    mem_rss_bytes = int(system.get("mem_rss_bytes") or 0)

    last_seen = now_unix_ms()

    LATEST[relay_id] = RelayLatest(
        relay_id=relay_id,
        name=name,
        exit=exit_role,
        or_port=int(or_port) if or_port is not None else None,
        tor_version=tor_version,
        tor_uptime_sec=tor_uptime_sec,
        bps_instant_in=bps_in_instant,
        bps_instant_out=bps_out_instant,
        bps_avg_1m_in=bps_in_avg1m,
        bps_avg_1m_out=bps_out_avg1m,
        bytes_read_total=bytes_read_total,
        bytes_written_total=bytes_written_total,
        conns_opened=conns_opened,
        cpu_pct=cpu_pct,
        mem_rss_bytes=mem_rss_bytes,
        last_seen_unix_ms=last_seen,
    )

    # Series update (last-sample-wins per minute bucket)
    bt = bucket_ts(last_seen)
    series = SERIES.setdefault(relay_id, RelaySeries())
    pts = series.points
    if pts and pts[-1][0] == bt:
        pts[-1] = (bt, bps_in_instant, bps_out_instant, conns_opened)
    else:
        pts.append((bt, bps_in_instant, bps_out_instant, conns_opened))

    return {"ok": True}


@app.get("/api/v1/snapshot")
def snapshot(range_days: int = DEFAULT_RANGE_DAYS, top: int = 20):
    """
    Returns:
      - timestamps aligned
      - per-relay series (limited to top N by current out bps)
      - latest relay states
    """
    # Determine selected relays
    relays = list(LATEST.values())
    relays.sort(key=lambda r: r.bps_instant_out, reverse=True)
    selected = relays[:max(1, top)]
    selected_ids = [r.relay_id for r in selected]

    # # Build timestamps from server "now"
    # end_bt = bucket_ts(now_unix_ms())
    # start_bt = end_bt - int(range_days * 24 * 3600)
    # step = BUCKET_SECONDS
    # timestamps = list(range(start_bt, end_bt + 1, step))

    # Compute available time window from stored points (auto-zoom)  DEFINTION SUR LAXE X DE ECHARTS!!!!!!!!!!!!!
    end_bt = bucket_ts(now_unix_ms())
    max_window_sec = int(range_days * 24 * 3600)
    min_allowed = end_bt - max_window_sec

    min_ts = None
    max_ts = None

    for rid in selected_ids:
        pts = SERIES.get(rid, RelaySeries()).points
        if not pts:
            continue
        # pts are chronological (deque append), each entry = (bucket_ts, ...)
        rid_min = pts[0][0]
        rid_max = pts[-1][0]
        if min_ts is None or rid_min < min_ts:
            min_ts = rid_min
        if max_ts is None or rid_max > max_ts:
            max_ts = rid_max

    if min_ts is None or max_ts is None:
        # no data at all -> keep a tiny window (e.g. last hour) to avoid weird charts
        min_ts = end_bt - 3600
        max_ts = end_bt

    # Clamp to max range_days
    if min_ts < min_allowed:
        min_ts = min_allowed
    if max_ts > end_bt:
        max_ts = end_bt

    step = BUCKET_SECONDS
    timestamps = list(range(min_ts, max_ts + 1, step))
    ############################################################################################################""





    # Build series dicts: relay_id -> values aligned with timestamps
    def series_for(relay_id: str):
        points = SERIES.get(relay_id, RelaySeries()).points
        # Map for quick align
        m = {ts: (in_bps, out_bps, conns) for ts, in_bps, out_bps, conns in points}
        in_arr, out_arr, conns_arr = [], [], []
        for ts in timestamps:
            v = m.get(ts)
            if v is None:
                in_arr.append(None)
                out_arr.append(None)
                conns_arr.append(None)
            else:
                in_arr.append(v[0])
                out_arr.append(v[1])
                conns_arr.append(v[2])
        return in_arr, out_arr, conns_arr

    bw_in = {}
    bw_out = {}
    conns = {}

    for rid in selected_ids:
        in_arr, out_arr, conns_arr = series_for(rid)
        bw_in[rid] = in_arr
        bw_out[rid] = out_arr
        conns[rid] = conns_arr

    return {
        "server_time_unix_ms": now_unix_ms(),
        "range_days": range_days,
        "step_sec": BUCKET_SECONDS,
        "timestamps": timestamps,
        "selected_relays": selected_ids,
        "latest": [r.__dict__ for r in relays],  # full list for table/cards
        "series": {
            "bandwidth": {"in_bps": bw_in, "out_bps": bw_out},
            "connections": {"opened": conns},
        },
    }


@app.get("/health")
def health():
    return {"ok": True, "relays": len(LATEST)}
