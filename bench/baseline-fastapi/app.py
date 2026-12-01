"""Equivalent Python FastAPI async data-plane baseline for same-host benchmarking.

Implements the same data-plane hot path as the Go gateway:
- In-memory routing snapshot refreshed from PostgreSQL + Redis Pub/Sub gw:config:reload
- Virtual Key SHA-256 + hmac.compare_digest validation and Channel AES-256-GCM decryption
- Identical Redis Lua Reserve / Commit admission scripts
- httpx.AsyncClient SSE streaming proxy for /v1/chat/completions and /v1/responses
- Non-blocking asyncio.Queue batch ledger persistence into PostgreSQL
"""

from __future__ import annotations

import asyncio
import base64
import contextlib
from dataclasses import dataclass
from datetime import datetime, timezone
import hashlib
import hmac
import json
import os
import random
import time
from typing import Any
import uuid

import asyncpg
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from fastapi import FastAPI, Request, Response
from fastapi.responses import JSONResponse, StreamingResponse
import httpx
import redis.asyncio as aioredis

RESERVE_LUA = """
local quotaKey = KEYS[1]
local tpmKey   = KEYS[2]
local expKey   = KEYS[3]
local leaseKey = KEYS[4]
local vkeyKey  = KEYS[5]

local lease_id         = ARGV[1]
local reserved         = tonumber(ARGV[2])
local lease_ttl_ms     = tonumber(ARGV[3])
local lease_pexpire_ms = tonumber(ARGV[4])
local arg_total_cap    = tonumber(ARGV[5])
local arg_snap_used    = tonumber(ARGV[6])
local tpm_limit        = tonumber(ARGV[7])
local rpm_limit        = tonumber(ARGV[8])
local lease_prefix     = ARGV[9]

local t = redis.call('TIME')
local now_ms = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)

local expired = redis.call('ZRANGEBYSCORE', expKey, '-inf', now_ms, 'LIMIT', 0, 32)
local swept_count = #expired
local swept_tokens = 0
if swept_count > 0 then
    for i = 1, swept_count do
        local member = expired[i]
        local sep = string.find(member, ':', 1, true)
        if sep ~= nil then
            local exp_lid = string.sub(member, 1, sep - 1)
            local exp_tok = tonumber(string.sub(member, sep + 1)) or 0
            swept_tokens = swept_tokens + exp_tok
            redis.call('DEL', lease_prefix .. exp_lid)
        end
        redis.call('ZREM', expKey, member)
    end
end

local quota_exists = redis.call('EXISTS', quotaKey) == 1
local total_cap = arg_total_cap
local remaining = 0
local active_reserved = 0
local quota_dirty = false

if not quota_exists then
    if total_cap >= 0 then
        remaining = math.max(0, total_cap - arg_snap_used)
    end
    quota_dirty = true
else
    local qv = redis.call('HMGET', quotaKey, 'remaining', 'total_cap', 'active_reserved')
    remaining = tonumber(qv[1]) or 0
    local stored_cap = tonumber(qv[2])
    if stored_cap == nil then
        stored_cap = -1
    end
    active_reserved = tonumber(qv[3]) or 0

    if swept_tokens > 0 then
        active_reserved = math.max(0, active_reserved - swept_tokens)
        if stored_cap >= 0 then
            remaining = math.min(stored_cap, math.max(0, remaining + swept_tokens))
        end
        quota_dirty = true
    end

    if stored_cap ~= arg_total_cap then
        if arg_total_cap < 0 then
            total_cap = -1
            remaining = 0
        elseif stored_cap < 0 then
            total_cap = arg_total_cap
            remaining = math.max(0, arg_total_cap - arg_snap_used - active_reserved)
        else
            total_cap = arg_total_cap
            remaining = math.max(0, remaining + (arg_total_cap - stored_cap))
        end
        quota_dirty = true
    else
        total_cap = stored_cap
    end
end

if quota_dirty then
    redis.call('HSET', quotaKey, 'remaining', remaining, 'total_cap', total_cap, 'active_reserved', active_reserved)
end

local function refill_bucket(key, limit)
    if limit <= 0 then
        return 0, 0, 0, false
    end
    local vals = redis.call('HMGET', key, 'tokens', 'last_refill_ms', 'rem')
    local tokens = tonumber(vals[1])
    local last_ms = tonumber(vals[2])
    local rem = tonumber(vals[3]) or 0
    if tokens == nil or last_ms == nil then
        return limit, now_ms, 0, true
    end
    if now_ms <= last_ms then
        if tokens > limit then
            tokens = limit
            return tokens, last_ms, rem, true
        end
        return tokens, last_ms, rem, false
    end
    local elapsed = now_ms - last_ms
    if elapsed > 60000 then
        elapsed = 60000
    end
    local num = elapsed * limit + rem
    local added = math.floor(num / 60000)
    local new_rem = num % 60000
    local new_tokens = tokens + added
    if new_tokens >= limit then
        new_tokens = limit
        new_rem = 0
    end
    return new_tokens, now_ms, new_rem, true
end

local tpm_tokens, tpm_ms, tpm_rem, tpm_dirty = refill_bucket(tpmKey, tpm_limit)
local rpm_tokens, rpm_ms, rpm_rem, rpm_dirty = refill_bucket(vkeyKey, rpm_limit)

if total_cap >= 0 and remaining < reserved then
    if tpm_dirty then
        redis.call('HSET', tpmKey, 'tokens', tpm_tokens, 'last_refill_ms', tpm_ms, 'rem', tpm_rem)
    end
    local retry_after = 60
    local earliest = redis.call('ZRANGE', expKey, 0, 0, 'WITHSCORES')
    if #earliest >= 2 then
        local exp_ms = tonumber(earliest[2])
        local diff_sec = math.ceil((exp_ms - now_ms) / 1000)
        local max_sec = math.max(1, math.ceil(lease_ttl_ms / 1000))
        if diff_sec < 1 then
            diff_sec = 1
        elseif diff_sec > max_sec then
            diff_sec = max_sec
        end
        retry_after = diff_sec
    end
    return {0, 'quota_exceeded', retry_after, swept_count}
end

if tpm_limit > 0 and tpm_tokens < reserved then
    if tpm_dirty then
        redis.call('HSET', tpmKey, 'tokens', tpm_tokens, 'last_refill_ms', tpm_ms, 'rem', tpm_rem)
    end
    local deficit = reserved - tpm_tokens
    local retry_after = math.ceil((deficit * 60) / tpm_limit)
    if retry_after < 1 then
        retry_after = 1
    end
    return {0, 'rate_limit_exceeded_tpm', retry_after, swept_count}
end

if rpm_limit > 0 and rpm_tokens < 1 then
    if tpm_dirty then
        redis.call('HSET', tpmKey, 'tokens', tpm_tokens, 'last_refill_ms', tpm_ms, 'rem', tpm_rem)
    end
    if rpm_dirty then
        redis.call('HSET', vkeyKey, 'tokens', rpm_tokens, 'last_refill_ms', rpm_ms, 'rem', rpm_rem)
    end
    local retry_after = math.ceil(60 / rpm_limit)
    if retry_after < 1 then
        retry_after = 1
    end
    return {0, 'rate_limit_exceeded_rpm', retry_after, swept_count}
end

local track_lease = (total_cap >= 0 or tpm_limit > 0) and 1 or 0
if track_lease == 1 then
    if total_cap >= 0 then
        remaining = remaining - reserved
    end
    active_reserved = active_reserved + reserved
    redis.call('HSET', quotaKey, 'remaining', remaining, 'total_cap', total_cap, 'active_reserved', active_reserved)

    local exp_at_ms = now_ms + lease_ttl_ms
    redis.call('HSET', leaseKey, 'reserved_tokens', reserved, 'expire_at_ms', exp_at_ms)
    redis.call('PEXPIRE', leaseKey, lease_pexpire_ms)
    redis.call('ZADD', expKey, exp_at_ms, lease_id .. ':' .. tostring(reserved))
end

if tpm_limit > 0 then
    tpm_tokens = tpm_tokens - reserved
    redis.call('HSET', tpmKey, 'tokens', tpm_tokens, 'last_refill_ms', tpm_ms, 'rem', tpm_rem)
end

if rpm_limit > 0 then
    rpm_tokens = rpm_tokens - 1
    redis.call('HSET', vkeyKey, 'tokens', rpm_tokens, 'last_refill_ms', rpm_ms, 'rem', rpm_rem)
end

return {1, 'allowed', track_lease, swept_count}
"""

COMMIT_LUA = """
local quotaKey = KEYS[1]
local tpmKey   = KEYS[2]
local expKey   = KEYS[3]
local leaseKey = KEYS[4]

local lease_id = ARGV[1]
local actual   = tonumber(ARGV[2])
local tpm_limit = tonumber(ARGV[3]) or 0

local reserved = tonumber(redis.call('HGET', leaseKey, 'reserved_tokens'))
if reserved == nil then
    return {0, 'expired_or_missing'}
end

redis.call('DEL', leaseKey)
redis.call('ZREM', expKey, lease_id .. ':' .. tostring(reserved))

local delta = reserved - actual

if redis.call('EXISTS', quotaKey) == 1 then
    local qv = redis.call('HMGET', quotaKey, 'remaining', 'total_cap', 'active_reserved')
    local remaining = tonumber(qv[1]) or 0
    local total_cap = tonumber(qv[2])
    if total_cap == nil then
        total_cap = -1
    end
    local active_reserved = math.max(0, (tonumber(qv[3]) or 0) - reserved)
    if total_cap >= 0 then
        remaining = math.min(total_cap, math.max(0, remaining + delta))
    end
    redis.call('HSET', quotaKey, 'remaining', remaining, 'total_cap', total_cap, 'active_reserved', active_reserved)
end

if tpm_limit > 0 and redis.call('EXISTS', tpmKey) == 1 then
    local cur_tpm = tonumber(redis.call('HGET', tpmKey, 'tokens'))
    if cur_tpm ~= nil then
        local next_tpm = cur_tpm + delta
        if next_tpm < 0 then
            next_tpm = 0
        elseif next_tpm > tpm_limit then
            next_tpm = tpm_limit
        end
        redis.call('HSET', tpmKey, 'tokens', next_tpm)
    end
end

return {1, 'committed'}
"""

BATCH_LEDGER_SQL = """
WITH inserted AS (
    INSERT INTO ledger_entries (
        request_id, tenant_id, virtual_key_id, model_id, channel_id,
        endpoint, upstream_model, stream, input_tokens, output_tokens,
        total_tokens, usage_estimated, http_status, ttft_ms, duration_ms,
        error_code, created_at
    )
    SELECT * FROM UNNEST(
        $1::text[], $2::uuid[], $3::uuid[], $4::uuid[], $5::uuid[],
        $6::text[], $7::text[], $8::boolean[], $9::int4[], $10::int4[],
        $11::int4[], $12::boolean[], $13::int4[], $14::int4[], $15::int4[],
        $16::text[], $17::timestamptz[]
    )
    ON CONFLICT (request_id) DO NOTHING
    RETURNING tenant_id, total_tokens
),
agg AS (
    SELECT tenant_id, SUM(total_tokens)::bigint AS delta
    FROM inserted
    WHERE total_tokens > 0
    GROUP BY tenant_id
)
UPDATE tenants t
SET used_quota_tokens = t.used_quota_tokens + agg.delta,
    updated_at = now()
FROM agg
WHERE t.id = agg.tenant_id
"""


def _parse_duration_sec(raw: str, default: float) -> float:
    s = (raw or "").strip().lower()
    if not s:
        return default
    if s.endswith("ms"):
        return max(0.001, float(s[:-2]) / 1000.0)
    if s.endswith("s"):
        return max(0.001, float(s[:-1]))
    if s.endswith("m"):
        return max(0.001, float(s[:-1]) * 60.0)
    return max(0.001, float(s))


def _decode_master_key(raw: str) -> bytes:
    s = raw.strip()
    if len(s) == 64:
        try:
            b = bytes.fromhex(s)
            if len(b) == 32:
                return b
        except ValueError:
            pass
    for pad in ("", "=", "=="):
        try:
            b = base64.b64decode(s + pad)
            if len(b) == 32:
                return b
        except Exception:
            continue
    raise ValueError("GATEWAY_MASTER_KEY must be 32-byte hex or base64")


@dataclass(slots=True)
class Snapshot:
    tenants: dict[uuid.UUID, dict[str, Any]]
    vkeys_by_hash: dict[bytes, dict[str, Any]]
    models_by_name: dict[str, dict[str, Any]]
    channels_by_id: dict[uuid.UUID, dict[str, Any]]
    routes_by_model: dict[uuid.UUID, list[dict[str, Any]]]


class AppState:
    def __init__(self) -> None:
        self.dsn = os.environ["GATEWAY_POSTGRES_DSN"]
        self.redis_addr = os.getenv("GATEWAY_REDIS_ADDR", "127.0.0.1:6379")
        self.redis_password = os.getenv("GATEWAY_REDIS_PASSWORD") or None
        self.aes = AESGCM(_decode_master_key(os.environ["GATEWAY_MASTER_KEY"]))
        self.lease_ttl_ms = max(1000, int(_parse_duration_sec(os.getenv("GATEWAY_ADMISSION_LEASE_TTL", "180s"), 180.0) * 1000))
        self.default_max_output = int(os.getenv("GATEWAY_ADMISSION_DEFAULT_MAX_OUTPUT_TOKENS", "4096"))
        self.refresh_sec = _parse_duration_sec(os.getenv("GATEWAY_RELAY_SNAPSHOT_REFRESH_INTERVAL", "10s"), 10.0)
        self.pg_pool: asyncpg.Pool | None = None
        self.rdb: aioredis.Redis | None = None
        self.http: httpx.AsyncClient | None = None
        self.reserve_sha: str | None = None
        self.commit_sha: str | None = None
        self.snapshot = Snapshot({}, {}, {}, {}, {})
        self.ledger_queue: asyncio.Queue[dict[str, Any]] = asyncio.Queue(maxsize=4096)
        self._tasks: list[asyncio.Task[Any]] = []

    async def reload_snapshot(self) -> None:
        assert self.pg_pool is not None
        async with self.pg_pool.acquire() as conn:
            t_rows = await conn.fetch(
                "SELECT id, name, total_quota_tokens, used_quota_tokens, tpm_limit, max_single_request_tokens, status FROM tenants"
            )
            vk_rows = await conn.fetch(
                "SELECT id, tenant_id, key_hash, allowed_models, rpm_limit, status, expires_at FROM virtual_keys"
            )
            m_rows = await conn.fetch("SELECT id, name, enabled FROM models")
            c_rows = await conn.fetch(
                "SELECT id, name, base_url, protocol_mode, encrypted_api_key, api_key_nonce, enabled FROM channels"
            )
            r_rows = await conn.fetch(
                "SELECT id, model_id, channel_id, priority, weight, upstream_model, enabled FROM routes ORDER BY priority ASC, id ASC"
            )

        tenants = {row["id"]: dict(row) for row in t_rows}
        vkeys: dict[bytes, dict[str, Any]] = {}
        for row in vk_rows:
            d = dict(row)
            allowed = d["allowed_models"]
            if isinstance(allowed, str):
                allowed = json.loads(allowed)
            d["allowed_models"] = list(allowed or [])
            vkeys[bytes(row["key_hash"])] = d

        models = {row["name"]: dict(row) for row in m_rows}
        channels: dict[uuid.UUID, dict[str, Any]] = {}
        for row in c_rows:
            d = dict(row)
            if d["enabled"]:
                d["api_key"] = self.aes.decrypt(bytes(d["api_key_nonce"]), bytes(d["encrypted_api_key"]), None).decode("utf-8")
            else:
                d["api_key"] = ""
            channels[row["id"]] = d

        routes: dict[uuid.UUID, list[dict[str, Any]]] = {}
        for row in r_rows:
            if not row["enabled"]:
                continue
            routes.setdefault(row["model_id"], []).append(dict(row))

        self.snapshot = Snapshot(tenants, vkeys, models, channels, routes)

    def authenticate_vk(self, raw_token: str) -> tuple[dict[str, Any], dict[str, Any]] | None:
        digest = hashlib.sha256(raw_token.encode("utf-8")).digest()
        snap = self.snapshot
        vk = snap.vkeys_by_hash.get(digest)
        if vk is None or not hmac.compare_digest(digest, vk["key_hash"]):
            return None
        matched = vk
        if matched["status"] != "active":
            return None
        exp = matched.get("expires_at")
        if exp is not None and exp <= datetime.now(timezone.utc):
            return None
        tenant = snap.tenants.get(matched["tenant_id"])
        if tenant is None or tenant["status"] != "active":
            return None
        return tenant, matched

    def enqueue_ledger(self, entry: dict[str, Any]) -> None:
        with contextlib.suppress(asyncio.QueueFull):
            self.ledger_queue.put_nowait(entry)


state: AppState | None = None


def _openai_error(status: int, err_type: str, code: str, message: str) -> JSONResponse:
    return JSONResponse(
        status_code=status,
        content={"error": {"message": message, "type": err_type, "code": code, "param": None}},
    )


async def _refresh_loop(st: AppState) -> None:
    while True:
        await asyncio.sleep(st.refresh_sec)
        with contextlib.suppress(Exception):
            await st.reload_snapshot()


async def _pubsub_loop(st: AppState) -> None:
    assert st.rdb is not None
    while True:
        try:
            pubsub = st.rdb.pubsub()
            await pubsub.subscribe("gw:config:reload")
            async for msg in pubsub.listen():
                if msg.get("type") == "message":
                    await st.reload_snapshot()
        except asyncio.CancelledError:
            raise
        except Exception:
            await asyncio.sleep(1.0)


async def _ledger_loop(st: AppState) -> None:
    batch: list[dict[str, Any]] = []
    while True:
        try:
            item = await asyncio.wait_for(st.ledger_queue.get(), timeout=0.5)
            batch.append(item)
            while len(batch) < 128:
                try:
                    batch.append(st.ledger_queue.get_nowait())
                except asyncio.QueueEmpty:
                    break
        except asyncio.TimeoutError:
            pass
        except asyncio.CancelledError:
            while not st.ledger_queue.empty():
                batch.append(st.ledger_queue.get_nowait())
            if batch:
                await _flush_batch(st, batch)
            raise

        if batch:
            await _flush_batch(st, batch)
            batch.clear()


async def _flush_batch(st: AppState, batch: list[dict[str, Any]]) -> None:
    assert st.pg_pool is not None
    with contextlib.suppress(Exception):
        async with st.pg_pool.acquire() as conn:
            await conn.execute(
                BATCH_LEDGER_SQL,
                [e["request_id"] for e in batch],
                [e["tenant_id"] for e in batch],
                [e["virtual_key_id"] for e in batch],
                [e["model_id"] for e in batch],
                [e["channel_id"] for e in batch],
                [e["endpoint"] for e in batch],
                [e["upstream_model"] for e in batch],
                [e["stream"] for e in batch],
                [e["input_tokens"] for e in batch],
                [e["output_tokens"] for e in batch],
                [e["total_tokens"] for e in batch],
                [e["usage_estimated"] for e in batch],
                [e["http_status"] for e in batch],
                [e["ttft_ms"] for e in batch],
                [e["duration_ms"] for e in batch],
                [e["error_code"] for e in batch],
                [e["created_at"] for e in batch],
            )


@contextlib.asynccontextmanager
async def lifespan(_: FastAPI):
    global state
    st = AppState()
    st.pg_pool = await asyncpg.create_pool(dsn=st.dsn, min_size=2, max_size=20)
    host, _, port = st.redis_addr.partition(":")
    pool = aioredis.BlockingConnectionPool(
        host=host,
        port=int(port or 6379),
        password=st.redis_password,
        max_connections=128,
        timeout=15.0,
        decode_responses=False,
    )
    st.rdb = aioredis.Redis(connection_pool=pool)
    st.http = httpx.AsyncClient(
        limits=httpx.Limits(max_connections=4096, max_keepalive_connections=512),
        timeout=httpx.Timeout(connect=15.0, read=60.0, write=30.0, pool=30.0),
    )
    await st.reload_snapshot()
    st.reserve_sha = await st.rdb.script_load(RESERVE_LUA)
    st.commit_sha = await st.rdb.script_load(COMMIT_LUA)
    st._tasks = [
        asyncio.create_task(_refresh_loop(st)),
        asyncio.create_task(_pubsub_loop(st)),
        asyncio.create_task(_ledger_loop(st)),
    ]
    state = st
    try:
        yield
    finally:
        for task in st._tasks:
            task.cancel()
        await asyncio.gather(*st._tasks, return_exceptions=True)
        await st.http.aclose()
        await st.rdb.aclose()
        await st.pg_pool.close()


app = FastAPI(title="FastAPI Gateway Baseline", lifespan=lifespan)


@app.get("/healthz")
async def healthz() -> dict[str, str]:
    return {"status": "ok"}


@app.get("/readyz")
async def readyz() -> Response:
    assert state is not None and state.pg_pool is not None and state.rdb is not None
    try:
        async with state.pg_pool.acquire() as conn:
            await conn.fetchval("SELECT 1")
        await state.rdb.ping()
        return JSONResponse({"status": "ready"})
    except Exception:
        return JSONResponse(status_code=503, content={"status": "not_ready"})


async def _handle_inference(request: Request, endpoint: str) -> Response:
    assert state is not None and state.rdb is not None and state.http is not None
    started = time.perf_counter()
    req_id = request.headers.get("X-Request-Id") or str(uuid.uuid4())

    auth_hdr = (request.headers.get("Authorization") or "").strip()
    if not auth_hdr.lower().startswith("bearer "):
        return _openai_error(401, "authentication_error", "invalid_api_key", "missing bearer header")
    ident = state.authenticate_vk(auth_hdr[7:].strip())
    if ident is None:
        return _openai_error(401, "authentication_error", "invalid_api_key", "invalid virtual key")
    tenant, vk = ident

    raw_body = await request.body()
    try:
        payload = json.loads(raw_body)
    except Exception:
        return _openai_error(400, "invalid_request_error", "invalid_json", "invalid json body")

    model_name = (payload.get("model") or "").strip()
    if not model_name:
        return _openai_error(400, "invalid_request_error", "invalid_request", "model is required")

    if endpoint == "/v1/responses" and (payload.get("previous_response_id") or payload.get("store") is True):
        return _openai_error(400, "invalid_request_error", "stateless_violation", "stateless responses mode")

    allowed_models = vk["allowed_models"]
    if "*" not in allowed_models and model_name not in allowed_models:
        return _openai_error(403, "permission_error", "model_not_allowed", "model not allowed")

    snap = state.snapshot
    model = snap.models_by_name.get(model_name)
    if model is None or not model["enabled"]:
        return _openai_error(404, "invalid_request_error", "model_not_found", "model not found")

    candidates = []
    for rt in snap.routes_by_model.get(model["id"], []):
        ch = snap.channels_by_id.get(rt["channel_id"])
        if ch is None or not ch["enabled"]:
            continue
        pm = ch["protocol_mode"]
        if endpoint == "/v1/chat/completions" and pm not in ("chat_completions_only", "dual"):
            continue
        if endpoint == "/v1/responses" and pm not in ("responses_only", "dual"):
            continue
        candidates.append((rt, ch))
    if not candidates:
        return _openai_error(503, "server_error", "service_unavailable", "no channel available")

    # Sort/select preserving priority tier order with weighted shuffle.
    candidates.sort(key=lambda item: (item[0]["priority"], -random.random() * max(1, item[0]["weight"])))

    stream = bool(payload.get("stream", False))
    max_out_key = "max_output_tokens" if endpoint == "/v1/responses" else "max_tokens"
    max_out = int(payload.get(max_out_key) or state.default_max_output)
    est_in = max(1, (len(raw_body) + 3) // 4) if raw_body else 0
    reserved = est_in + max_out

    if reserved > tenant["max_single_request_tokens"] or (tenant["total_quota_tokens"] is not None and reserved > tenant["total_quota_tokens"]):
        return _openai_error(400, "invalid_request_error", "invalid_request", "exceeds quota limit")

    tid = str(tenant["id"])
    vkid = str(vk["id"])
    lease_id = str(uuid.uuid4())
    total_cap = -1 if tenant["total_quota_tokens"] is None else int(tenant["total_quota_tokens"])
    keys = [
        f"gw:quota:{{{tid}}}",
        f"gw:tpm:{{{tid}}}",
        f"gw:leases:exp:{{{tid}}}",
        f"gw:lease:{{{tid}}}:{lease_id}",
        f"gw:vkey_rl:{{{tid}}}:{vkid}",
    ]
    try:
        res = await state.rdb.evalsha(
            state.reserve_sha,
            5,
            *keys,
            lease_id,
            reserved,
            state.lease_ttl_ms,
            state.lease_ttl_ms + 60000,
            total_cap,
            int(tenant["used_quota_tokens"]),
            int(tenant["tpm_limit"]),
            int(vk["rpm_limit"]),
            f"gw:lease:{{{tid}}}:",
        )
    except Exception:
        return _openai_error(503, "server_error", "redis_unavailable", "redis admission error")
    if int(res[0]) != 1:
        reason = res[1].decode() if isinstance(res[1], bytes) else str(res[1])
        retry_after = max(1, int(res[2]))
        return JSONResponse(
            status_code=429,
            headers={"Retry-After": str(retry_after)},
            content={"error": {"message": reason, "type": "rate_limit_error", "code": reason, "param": None}},
        )

    track_lease = int(res[2]) == 1
    out_payload = dict(payload)
    if stream and endpoint == "/v1/chat/completions":
        so = dict(out_payload.get("stream_options") or {})
        so["include_usage"] = True
        out_payload["stream_options"] = so

    rt, ch = candidates[0]
    upstream_model = rt["upstream_model"] or model_name
    out_payload["model"] = upstream_model
    base_url = ch["base_url"].rstrip("/")
    upstream_url = base_url + (endpoint[3:] if base_url.endswith("/v1") else endpoint)
    headers = {"Content-Type": "application/json", "Authorization": f"Bearer {ch['api_key']}"}
    if stream:
        headers["Accept"] = "text/event-stream"

    async def commit(actual_total: int) -> None:
        if not track_lease:
            return
        with contextlib.suppress(Exception):
            await state.rdb.evalsha(
                state.commit_sha,
                4,
                f"gw:quota:{{{tid}}}",
                f"gw:tpm:{{{tid}}}",
                f"gw:leases:exp:{{{tid}}}",
                f"gw:lease:{{{tid}}}:{lease_id}",
                lease_id,
                max(0, actual_total),
                int(tenant["tpm_limit"]),
            )

    if not stream:
        resp = await state.http.post(upstream_url, json=out_payload, headers=headers)
        dur_ms = max(0, int((time.perf_counter() - started) * 1000))
        if resp.status_code != 200:
            await commit(0)
            return Response(content=resp.content, status_code=resp.status_code, media_type="application/json")
        data = resp.json()
        usage = data.get("usage") or {}
        in_tok = int(usage.get("prompt_tokens") or usage.get("input_tokens") or est_in)
        out_tok = int(usage.get("completion_tokens") or usage.get("output_tokens") or 1)
        tot_tok = int(usage.get("total_tokens") or (in_tok + out_tok))
        await commit(tot_tok)
        state.enqueue_ledger({
            "request_id": req_id,
            "tenant_id": tenant["id"],
            "virtual_key_id": vk["id"],
            "model_id": model["id"],
            "channel_id": ch["id"],
            "endpoint": endpoint,
            "upstream_model": upstream_model,
            "stream": False,
            "input_tokens": in_tok,
            "output_tokens": out_tok,
            "total_tokens": tot_tok,
            "usage_estimated": False,
            "http_status": 200,
            "ttft_ms": 0,
            "duration_ms": dur_ms,
            "error_code": "",
            "created_at": datetime.now(timezone.utc),
        })
        return Response(content=resp.content, status_code=200, media_type="application/json", headers={"X-Request-Id": req_id})

    req_cm = state.http.stream("POST", upstream_url, json=out_payload, headers=headers)
    try:
        upstream_resp = await req_cm.__aenter__()
    except Exception:
        await commit(0)
        return _openai_error(502, "upstream_error", "upstream_error", "upstream connection failed")
    if upstream_resp.status_code != 200:
        err_body = await upstream_resp.aread()
        await req_cm.__aexit__(None, None, None)
        await commit(0)
        return Response(content=err_body, status_code=upstream_resp.status_code, media_type="application/json")

    lines_iter = upstream_resp.aiter_lines()
    first_frame_lines: list[str] = []
    first_valid = False
    try:
        async for line in lines_iter:
            first_frame_lines.append(line)
            if line == "":
                if any(l.startswith("data:") and l[5:].strip() not in ("", "[DONE]") for l in first_frame_lines):
                    first_valid = True
                    break
                first_frame_lines.clear()
    except Exception:
        await req_cm.__aexit__(None, None, None)
        await commit(0)
        return _openai_error(502, "upstream_error", "upstream_error", "upstream failed before first event")

    if not first_valid:
        await req_cm.__aexit__(None, None, None)
        await commit(0)
        return _openai_error(502, "upstream_error", "upstream_error", "empty upstream stream")

    ttft_ms = max(0, int((time.perf_counter() - started) * 1000))

    async def stream_gen():
        in_tok = est_in
        out_tok = 0
        tot_tok = 0
        has_usage = False
        err_code = ""
        try:
            yield ("\n".join(first_frame_lines) + "\n").encode("utf-8")
            frame_lines: list[str] = []
            async for line in lines_iter:
                frame_lines.append(line)
                if line == "":
                    for fl in frame_lines:
                        if fl.startswith("data:"):
                            raw_d = fl[5:].strip()
                            if raw_d and raw_d != "[DONE]":
                                with contextlib.suppress(Exception):
                                    obj = json.loads(raw_d)
                                    u = obj.get("usage") or (obj.get("response") or {}).get("usage")
                                    if isinstance(u, dict):
                                        in_tok = int(u.get("prompt_tokens") or u.get("input_tokens") or in_tok)
                                        out_tok = int(u.get("completion_tokens") or u.get("output_tokens") or out_tok)
                                        tot_tok = int(u.get("total_tokens") or (in_tok + out_tok))
                                        has_usage = True
                    yield ("\n".join(frame_lines) + "\n").encode("utf-8")
                    frame_lines.clear()
        except asyncio.CancelledError:
            err_code = "client_canceled"
            raise
        except Exception:
            err_code = "upstream_error"
        finally:
            await req_cm.__aexit__(None, None, None)
            if not has_usage:
                tot_tok = in_tok + out_tok
            dur_ms = max(0, int((time.perf_counter() - started) * 1000))
            if err_code == "client_canceled":
                asyncio.create_task(commit(tot_tok))
            else:
                await commit(tot_tok)
            state.enqueue_ledger({
                "request_id": req_id,
                "tenant_id": tenant["id"],
                "virtual_key_id": vk["id"],
                "model_id": model["id"],
                "channel_id": ch["id"],
                "endpoint": endpoint,
                "upstream_model": upstream_model,
                "stream": True,
                "input_tokens": in_tok,
                "output_tokens": out_tok,
                "total_tokens": tot_tok,
                "usage_estimated": not has_usage,
                "http_status": 200,
                "ttft_ms": ttft_ms,
                "duration_ms": dur_ms,
                "error_code": err_code,
                "created_at": datetime.now(timezone.utc),
            })

    return StreamingResponse(
        stream_gen(),
        status_code=200,
        media_type="text/event-stream",
        headers={"Cache-Control": "no-cache", "X-Accel-Buffering": "no", "X-Request-Id": req_id},
    )


@app.post("/v1/chat/completions")
async def chat_completions(request: Request) -> Response:
    return await _handle_inference(request, "/v1/chat/completions")


@app.post("/v1/responses")
async def responses_api(request: Request) -> Response:
    return await _handle_inference(request, "/v1/responses")
