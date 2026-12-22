// ui-view-lru.js — UI 视图按需订阅 LRU 淘汰状态机与 cursor.ack 节流器（纯模块，零 DOM 依赖）。
//
// 权威设计：docs/arch/agent-topology-messaging.md §1.2.5 & §7.3
// 核心规则（老板拍板定型）：
//   1. attach(nodeId) 标记订阅；
//   2. onPushActivity(nodeId) 收到推送更新时立即移出 LRU 淘汰队列（免淘汰保护）；
//   3. onPushIdle(nodeId) 推送停止后从队尾插入 LRU 淘汰队列（最新位）；
//   4. 空闲 LRU 超出容量上限时，从队头淘汰最久未活跃节点并触发 onEvict(nodeId)（发 view.detach）；
//   5. recordAppliedSeq(nodeId, seq) 150ms 节流合并单调递增水位，驱动 cursor.ack 续租。

export const DEFAULT_IDLE_LRU_CAPACITY = 4;
export const DEFAULT_ACK_THROTTLE_MS = 150;
export const DEFAULT_LEASE_TTL_MS = 30_000;

function normalizeNodeID(value) {
  return typeof value === "string" ? value.trim() : "";
}

function normalizeCapacity(value) {
  const num = Number(value);
  if (!Number.isFinite(num) || num < 0) return DEFAULT_IDLE_LRU_CAPACITY;
  return Math.floor(num);
}

function normalizeNonNegativeInt(value, fallback = 0) {
  const num = Number(value);
  if (!Number.isFinite(num) || num < 0) return fallback;
  return Math.floor(num);
}

export function createUIViewLRU(options = {}) {
  const capacity = normalizeCapacity(options.capacity);
  const ackThrottleMs = normalizeNonNegativeInt(options.ackThrottleMs, DEFAULT_ACK_THROTTLE_MS);
  const leaseTtlMs = normalizeNonNegativeInt(options.leaseTtlMs, DEFAULT_LEASE_TTL_MS);
  const leaseRenewMs = options.leaseRenewMs !== undefined
    ? normalizeNonNegativeInt(options.leaseRenewMs, 0)
    : Math.floor(leaseTtlMs / 2);
  const onAttach = typeof options.onAttach === "function" ? options.onAttach : null;
  const onEvict = typeof options.onEvict === "function" ? options.onEvict : null;
  const onDetach = typeof options.onDetach === "function" ? options.onDetach : null;
  const onAck = typeof options.onAck === "function" ? options.onAck : null;
  const scheduleTimer = typeof options.setTimeout === "function"
    ? options.setTimeout
    : (fn, delay) => globalThis.setTimeout(fn, delay);
  const cancelTimer = typeof options.clearTimeout === "function"
    ? options.clearTimeout
    : (id) => globalThis.clearTimeout(id);

  // entries: Map<nodeId, { state: "active" | "idle", cursor, ackedSeq, pendingAckSeq, ackTimer, renewTimer }>
  const entries = new Map();
  // idleQueue: Set<nodeId>，利用 JS Set 的插入序维护队头（最旧）→ 队尾（最新）。
  const idleQueue = new Set();

  function moveToIdleTail(nodeId) {
    idleQueue.delete(nodeId);
    idleQueue.add(nodeId);
  }

  function clearAckTimer(entry) {
    if (entry && entry.ackTimer !== null) {
      cancelTimer(entry.ackTimer);
      entry.ackTimer = null;
    }
  }

  function clearRenewTimer(entry) {
    if (entry && entry.renewTimer !== null) {
      cancelTimer(entry.renewTimer);
      entry.renewTimer = null;
    }
  }

  // scheduleLeaseRenew 为仍处于已订阅状态（含停留在空闲 LRU 队列内）的节点按
  // leaseTtlMs/2 补发一次保活 cursor.ack(ackedSeq)，防止 30s ViewLease 超时误摘边。
  function scheduleLeaseRenew(nodeId) {
    const entry = entries.get(nodeId);
    if (!entry || !onAck || leaseRenewMs <= 0) return;
    clearRenewTimer(entry);
    entry.renewTimer = scheduleTimer(() => {
      const current = entries.get(nodeId);
      if (!current) return;
      current.renewTimer = null;
      const appliedSeq = Math.max(current.ackedSeq, current.pendingAckSeq);
      current.ackedSeq = appliedSeq;
      current.pendingAckSeq = appliedSeq;
      onAck(nodeId, { appliedSeq, leaseTtlMs, keepalive: true });
      scheduleLeaseRenew(nodeId);
    }, leaseRenewMs);
  }

  function flushAckFor(nodeId) {
    const entry = entries.get(nodeId);
    if (!entry) return false;
    clearAckTimer(entry);
    if (entry.pendingAckSeq > entry.ackedSeq) {
      const appliedSeq = entry.pendingAckSeq;
      entry.ackedSeq = appliedSeq;
      onAck?.(nodeId, { appliedSeq, leaseTtlMs });
      scheduleLeaseRenew(nodeId);
      return true;
    }
    return false;
  }

  function evictOverflow() {
    const evicted = [];
    while (idleQueue.size > capacity) {
      const oldest = idleQueue.values().next().value;
      if (oldest === undefined) break;
      idleQueue.delete(oldest);
      flushAckFor(oldest);
      const entry = entries.get(oldest);
      clearAckTimer(entry);
      clearRenewTimer(entry);
      entries.delete(oldest);
      evicted.push(oldest);
      onEvict?.(oldest);
      onDetach?.(oldest, { reason: "lru_evicted" });
    }
    return evicted;
  }

  function recordAppliedSeq(rawNodeID, rawSeq) {
    const nodeId = normalizeNodeID(rawNodeID);
    const entry = entries.get(nodeId);
    if (!entry) return false;
    const seq = normalizeNonNegativeInt(rawSeq, -1);
    if (seq < 0) return false;
    if (seq > entry.cursor) {
      entry.cursor = seq;
    }
    if (seq <= entry.ackedSeq || seq <= entry.pendingAckSeq) {
      return false;
    }
    entry.pendingAckSeq = seq;
    if (entry.ackTimer === null) {
      if (ackThrottleMs === 0) {
        flushAckFor(nodeId);
      } else {
        entry.ackTimer = scheduleTimer(() => {
          entry.ackTimer = null;
          flushAckFor(nodeId);
        }, ackThrottleMs);
      }
    }
    return true;
  }

  function attach(rawNodeID, { fromCursor = 0, active = false } = {}) {
    const nodeId = normalizeNodeID(rawNodeID);
    if (!nodeId) {
      return { attached: false, alreadySubscribed: false, evicted: [] };
    }
    const cursor = normalizeNonNegativeInt(fromCursor, 0);
    const existing = entries.get(nodeId);
    if (existing) {
      if (cursor > existing.cursor) existing.cursor = cursor;
      if (active) {
        existing.state = "active";
        idleQueue.delete(nodeId);
      } else if (existing.state === "idle") {
        moveToIdleTail(nodeId);
      }
      return { attached: false, alreadySubscribed: true, evicted: [] };
    }
    const entry = {
      state: active ? "active" : "idle",
      cursor,
      ackedSeq: cursor,
      pendingAckSeq: cursor,
      ackTimer: null,
      renewTimer: null
    };
    entries.set(nodeId, entry);
    onAttach?.(nodeId, { fromCursor: cursor });
    scheduleLeaseRenew(nodeId);
    let evicted = [];
    if (!active) {
      moveToIdleTail(nodeId);
      evicted = evictOverflow();
    }
    return { attached: true, alreadySubscribed: false, evicted };
  }

  function onPushActivity(rawNodeID, { seq } = {}) {
    const nodeId = normalizeNodeID(rawNodeID);
    const entry = entries.get(nodeId);
    if (!entry) return false;
    entry.state = "active";
    idleQueue.delete(nodeId);
    if (seq !== undefined) {
      recordAppliedSeq(nodeId, seq);
    }
    return true;
  }

  function onPushIdle(rawNodeID) {
    const nodeId = normalizeNodeID(rawNodeID);
    const entry = entries.get(nodeId);
    if (!entry) return { idle: false, evicted: [] };
    entry.state = "idle";
    moveToIdleTail(nodeId);
    const evicted = evictOverflow();
    return { idle: true, evicted };
  }

  function detach(rawNodeID, { reason = "manual" } = {}) {
    const nodeId = normalizeNodeID(rawNodeID);
    const entry = entries.get(nodeId);
    if (!entry) return false;
    flushAckFor(nodeId);
    clearAckTimer(entry);
    clearRenewTimer(entry);
    idleQueue.delete(nodeId);
    entries.delete(nodeId);
    onDetach?.(nodeId, { reason });
    return true;
  }

  function flushAck(rawNodeID) {
    if (rawNodeID !== undefined) {
      return flushAckFor(normalizeNodeID(rawNodeID));
    }
    let flushed = false;
    for (const nodeId of entries.keys()) {
      if (flushAckFor(nodeId)) flushed = true;
    }
    return flushed;
  }

  function dispose() {
    for (const entry of entries.values()) {
      clearAckTimer(entry);
      clearRenewTimer(entry);
    }
    idleQueue.clear();
    entries.clear();
  }

  return {
    attach,
    onPushActivity,
    onPushIdle,
    detach,
    recordAppliedSeq,
    flushAck,
    dispose,
    isSubscribed: (id) => entries.has(normalizeNodeID(id)),
    isProtected: (id) => entries.get(normalizeNodeID(id))?.state === "active",
    cursorOf: (id) => entries.get(normalizeNodeID(id))?.cursor ?? 0,
    idleOrder: () => [...idleQueue],
    snapshot: () => ({
      capacity,
      subscribed: [...entries.keys()],
      protected: [...entries.entries()].filter(([, e]) => e.state === "active").map(([id]) => id),
      idleOrder: [...idleQueue]
    })
  };
}
