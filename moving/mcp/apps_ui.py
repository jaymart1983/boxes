"""Self-contained MCP Apps (ui://) interactive HTML views for Moving Management.

Implements the MCP Apps extension (io.modelcontextprotocol/ui, protocol 2026-01-26):
- Zero external CDN/network dependencies (works in strict sandboxed iframes with no CSP openings).
- Zero raw HTML injection (DOM constructed via createElement + textContent only).
- Bidirectional JSON-RPC 2.0 over window.postMessage:
  - ui/initialize -> ui/notifications/initialized
  - ui/notifications/tool-input, ui/notifications/tool-result, ui/notifications/tool-cancelled
  - ui/notifications/host-context-changed, ui/notifications/size-changed
  - ui/resource-teardown, ping
  - tools/call (interactive box drill-down, live search, inline photo loading, quick edits)
  - ui/open-link (open boxes in the Moving Management PWA or Google Photos)
"""

from __future__ import annotations

BOX_CARD_URI = "ui://moving/box-card.html"
SEARCH_BOARD_URI = "ui://moving/search-results.html"

_SHARED_CSS = """
:root {
  --bg: var(--color-background-primary, #f7f4ee);
  --surface: var(--color-background-secondary, #ffffff);
  --surface-muted: var(--color-background-tertiary, #f1ede4);
  --text: var(--color-text-primary, #1f2421);
  --text-muted: var(--color-text-secondary, #5d645f);
  --border: var(--color-border-primary, #e2dcd0);
  --accent: #c96a16;
  --accent-soft: rgba(201, 106, 22, 0.13);
  --accent-text: #ffffff;
  --ok: #1f7a4c;
  --ok-soft: rgba(31, 122, 76, 0.13);
  --warn: #b45309;
  --warn-soft: rgba(180, 83, 9, 0.14);
  --danger: #b91c1c;
  --danger-soft: rgba(185, 28, 28, 0.13);
  --blue: #1d4ed8;
  --blue-soft: rgba(29, 78, 216, 0.12);
  --radius: 12px;
  --font: var(--font-sans, system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif);
  --mono: var(--font-mono, ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace);
}

@media (prefers-color-scheme: dark) {
  :root:not([data-theme="light"]) {
    --bg: var(--color-background-primary, #141716);
    --surface: var(--color-background-secondary, #1d2220);
    --surface-muted: var(--color-background-tertiary, #262c29);
    --text: var(--color-text-primary, #f3f1ec);
    --text-muted: var(--color-text-secondary, #a7b0aa);
    --border: var(--color-border-primary, #323a36);
    --accent: #f08a24;
    --accent-soft: rgba(240, 138, 36, 0.18);
    --ok: #4ade80;
    --ok-soft: rgba(74, 222, 128, 0.15);
    --warn: #fbbf24;
    --warn-soft: rgba(251, 191, 36, 0.16);
    --danger: #f87171;
    --danger-soft: rgba(248, 113, 113, 0.16);
    --blue: #60a5fa;
    --blue-soft: rgba(96, 165, 250, 0.16);
  }
}

:root[data-theme="dark"] {
  --bg: var(--color-background-primary, #141716);
  --surface: var(--color-background-secondary, #1d2220);
  --surface-muted: var(--color-background-tertiary, #262c29);
  --text: var(--color-text-primary, #f3f1ec);
  --text-muted: var(--color-text-secondary, #a7b0aa);
  --border: var(--color-border-primary, #323a36);
  --accent: #f08a24;
  --accent-soft: rgba(240, 138, 36, 0.18);
  --ok: #4ade80;
  --ok-soft: rgba(74, 222, 128, 0.15);
  --warn: #fbbf24;
  --warn-soft: rgba(251, 191, 36, 0.16);
  --danger: #f87171;
  --danger-soft: rgba(248, 113, 113, 0.16);
  --blue: #60a5fa;
  --blue-soft: rgba(96, 165, 250, 0.16);
}

* { box-sizing: border-box; }
html, body {
  margin: 0;
  padding: 0;
  background: var(--bg);
  color: var(--text);
  font-family: var(--font);
  font-size: 14px;
  line-height: 1.45;
}
#app {
  padding: 12px;
  max-width: 820px;
  margin: 0 auto;
}
.card {
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: var(--radius);
  padding: 14px;
}
.stack { display: flex; flex-direction: column; gap: 12px; }
.row { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.row-between { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 8px; }
.muted { color: var(--text-muted); }
.small { font-size: 12px; }
.mono { font-family: var(--mono); }

.box-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 56px;
  height: 44px;
  padding: 0 12px;
  border-radius: 10px;
  background: var(--accent);
  color: var(--accent-text);
  font-weight: 800;
  font-size: 20px;
  letter-spacing: -0.02em;
  flex-shrink: 0;
}
.box-badge.sm {
  min-width: 44px;
  height: 34px;
  padding: 0 9px;
  font-size: 15px;
  border-radius: 8px;
}
.title {
  margin: 0;
  font-size: 17px;
  font-weight: 700;
  line-height: 1.25;
}
.section-title {
  margin: 0 0 8px 0;
  font-size: 12px;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--text-muted);
}

.pill {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 600;
  background: var(--surface-muted);
  color: var(--text);
  border: 1px solid var(--border);
}
.pill.ok { background: var(--ok-soft); color: var(--ok); border-color: transparent; }
.pill.warn { background: var(--warn-soft); color: var(--warn); border-color: transparent; }
.pill.danger { background: var(--danger-soft); color: var(--danger); border-color: transparent; }
.pill.blue { background: var(--blue-soft); color: var(--blue); border-color: transparent; }
.pill.accent { background: var(--accent-soft); color: var(--accent); border-color: transparent; }

.btn {
  appearance: none;
  border: 1px solid var(--border);
  background: var(--surface-muted);
  color: var(--text);
  border-radius: 8px;
  padding: 6px 11px;
  font: inherit;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  transition: opacity 0.12s ease, border-color 0.12s ease;
}
.btn:hover:not(:disabled) { border-color: var(--accent); }
.btn:disabled { opacity: 0.55; cursor: default; }
.btn.primary { background: var(--accent); color: var(--accent-text); border-color: var(--accent); }
.btn.sm { padding: 4px 9px; font-size: 12px; }

.input, .select {
  appearance: none;
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--text);
  border-radius: 8px;
  padding: 7px 10px;
  font: inherit;
  font-size: 13px;
}
.input:focus, .select:focus { outline: 2px solid var(--accent); outline-offset: 1px; }

.location-bar {
  background: var(--surface-muted);
  border-radius: 9px;
  padding: 9px 11px;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.item-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.item-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
  padding: 7px 10px;
  border-radius: 8px;
  background: var(--surface-muted);
}
.item-name { font-weight: 600; }

.media-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
  gap: 10px;
}
.media-card {
  border: 1px solid var(--border);
  border-radius: 9px;
  overflow: hidden;
  background: var(--surface-muted);
  display: flex;
  flex-direction: column;
}
.media-thumb-wrap {
  position: relative;
  width: 100%;
  aspect-ratio: 4 / 3;
  background: var(--bg);
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
  cursor: pointer;
}
.media-thumb {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}
.media-body {
  padding: 7px 8px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.clamp-2 {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.tab {
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--text-muted);
  border-radius: 999px;
  padding: 5px 12px;
  font: inherit;
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
}
.tab.active {
  background: var(--accent);
  color: var(--accent-text);
  border-color: var(--accent);
}

.result-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(250px, 1fr));
  gap: 10px;
}
.result-card {
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 11px;
  display: flex;
  flex-direction: column;
  gap: 7px;
  transition: border-color 0.12s ease;
}
.result-card.clickable { cursor: pointer; }
.result-card.clickable:hover { border-color: var(--accent); }

.notice {
  padding: 10px 12px;
  border-radius: 9px;
  background: var(--surface-muted);
  color: var(--text-muted);
  font-size: 13px;
}
.notice.error { background: var(--danger-soft); color: var(--danger); }
.notice.ok { background: var(--ok-soft); color: var(--ok); }

.lightbox {
  position: fixed;
  inset: 0;
  background: rgba(0, 0, 0, 0.8);
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 14px;
  z-index: 50;
}
.lightbox-inner {
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 12px;
  max-width: 720px;
  width: 100%;
  max-height: 92vh;
  overflow: auto;
  padding: 12px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.lightbox-img {
  width: 100%;
  max-height: 60vh;
  object-fit: contain;
  border-radius: 8px;
  background: #000;
}
.add-form {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  padding-top: 6px;
}
.add-form .grow { flex: 1 1 150px; min-width: 120px; }
"""

_SHARED_JS = r"""
(function () {
  const PROTOCOL_VERSION = "2026-01-26";
  let nextId = 1;
  const pending = new Map();
  let initialized = false;
  let hostCapabilities = {};

  function el(tag, attrs, ...children) {
    const node = document.createElement(tag);
    if (attrs) {
      for (const [k, v] of Object.entries(attrs)) {
        if (v === null || v === undefined || v === false) continue;
        if (k === "class") node.className = String(v);
        else if (k === "text") node.textContent = String(v);
        else if (k.startsWith("on") && typeof v === "function") {
          node.addEventListener(k.slice(2).toLowerCase(), v);
        } else if (k === "disabled" && v === true) {
          node.disabled = true;
        } else if (k === "value") {
          node.value = String(v);
        } else {
          node.setAttribute(k, String(v));
        }
      }
    }
    for (const child of children) {
      if (child === null || child === undefined || child === false) continue;
      if (Array.isArray(child)) {
        for (const c of child) {
          if (c !== null && c !== undefined && c !== false) {
            node.appendChild(typeof c === "string" ? document.createTextNode(c) : c);
          }
        }
      } else {
        node.appendChild(typeof child === "string" ? document.createTextNode(child) : child);
      }
    }
    return node;
  }

  function postToHost(msg) {
    if (window.parent && window.parent !== window) {
      window.parent.postMessage(msg, "*");
    }
  }

  function request(method, params) {
    return new Promise((resolve, reject) => {
      const id = nextId++;
      pending.set(id, { resolve, reject });
      postToHost({ jsonrpc: "2.0", id, method, params: params || {} });
      setTimeout(() => {
        if (pending.has(id)) {
          pending.delete(id);
          reject(new Error("Host request timed out: " + method));
        }
      }, 20000);
    });
  }

  function notify(method, params) {
    postToHost({ jsonrpc: "2.0", method, params: params || {} });
  }

  function applyHostContext(ctx) {
    if (!ctx || typeof ctx !== "object") return;
    if (ctx.theme === "dark" || ctx.theme === "light") {
      document.documentElement.setAttribute("data-theme", ctx.theme);
    }
    const vars = ctx.styles && ctx.styles.variables;
    if (vars && typeof vars === "object") {
      for (const [k, v] of Object.entries(vars)) {
        if (k.startsWith("--") && typeof v === "string") {
          document.documentElement.style.setProperty(k, v);
        }
      }
    }
  }

  function parseToolPayload(result) {
    if (!result || typeof result !== "object") return null;
    if (result.structuredContent && typeof result.structuredContent === "object") {
      return result.structuredContent;
    }
    if (Array.isArray(result.content)) {
      for (const block of result.content) {
        if (block && block.type === "text" && typeof block.text === "string") {
          try {
            return JSON.parse(block.text);
          } catch (_) {
            return { text: block.text };
          }
        }
      }
    }
    return result;
  }

  function extractImageDataUrl(result) {
    if (!result || !Array.isArray(result.content)) return null;
    for (const block of result.content) {
      if (block && block.type === "image" && block.data) {
        const mime = block.mimeType || "image/jpeg";
        return "data:" + mime + ";base64," + block.data;
      }
    }
    return null;
  }

  function statusPillClass(status) {
    switch (status) {
      case "sealed":
      case "in_storage":
        return "pill blue";
      case "moved":
      case "unpacked":
        return "pill ok";
      case "packing":
        return "pill warn";
      default:
        return "pill";
    }
  }

  function dispositionPillClass(disp) {
    switch (disp) {
      case "donated":
        return "pill ok";
      case "sold":
        return "pill accent";
      case "trashed":
        return "pill danger";
      default:
        return "pill blue";
    }
  }

  function formatStatus(status) {
    return String(status || "unknown").replace(/_/g, " ");
  }

  function formatTimestamp(sec) {
    const total = Math.max(0, Math.floor(Number(sec) || 0));
    const m = Math.floor(total / 60);
    const s = total % 60;
    return m + ":" + String(s).padStart(2, "0");
  }

  async function callTool(name, args) {
    const res = await request("tools/call", { name, arguments: args || {} });
    if (res && res.isError) {
      const parsed = parseToolPayload(res);
      throw new Error((parsed && (parsed.error || parsed.text)) || "Tool call failed");
    }
    return res;
  }

  async function openLink(url) {
    if (!url || (!url.startsWith("https://") && !url.startsWith("http://"))) return;
    try {
      await request("ui/open-link", { url });
    } catch (_) {
      window.open(url, "_blank", "noopener,noreferrer");
    }
  }

  function reportSize() {
    const root = document.getElementById("app");
    if (!root) return;
    const rect = root.getBoundingClientRect();
    notify("ui/notifications/size-changed", {
      width: Math.ceil(rect.width),
      height: Math.ceil(document.documentElement.scrollHeight),
    });
  }

  function createPhotoCache() {
    const cache = new Map();
    return {
      async fetch(mediaId, keyframeId, size) {
        const key = mediaId + ":" + (keyframeId || "") + ":" + size;
        if (cache.has(key)) return cache.get(key);
        const args = { media_id: mediaId, size: size || "thumb" };
        if (keyframeId) args.keyframe_id = keyframeId;
        const p = callTool("get_photo", args)
          .then((res) => ({
            dataUrl: extractImageDataUrl(res),
            meta: parseToolPayload(res),
          }))
          .catch(() => ({ dataUrl: null, meta: null }));
        cache.set(key, p);
        return p;
      },
    };
  }

  function renderLightbox(mount, info, photoCache) {
    const imgWrap = el("div", { class: "notice", text: "Loading full photo..." });
    const overlay = el(
      "div",
      {
        class: "lightbox",
        onClick: (e) => {
          if (e.target === overlay) overlay.remove();
        },
      },
      el(
        "div",
        { class: "lightbox-inner" },
        el(
          "div",
          { class: "row-between" },
          el("strong", { text: info.title || "Photo" }),
          el(
            "div",
            { class: "row" },
            info.externalUrl
              ? el("button", {
                  class: "btn sm",
                  type: "button",
                  text: "Open External ↗",
                  onClick: () => openLink(info.externalUrl),
                })
              : null,
            el("button", {
              class: "btn sm",
              type: "button",
              text: "Close",
              onClick: () => overlay.remove(),
            })
          )
        ),
        imgWrap,
        info.caption ? el("div", { class: "small", text: info.caption }) : null,
        info.transcript
          ? el("div", { class: "notice small" }, el("strong", { text: "Transcript: " }), info.transcript)
          : null,
        info.visualNotes
          ? el("div", { class: "notice small" }, el("strong", { text: "Visual Notes: " }), info.visualNotes)
          : null
      )
    );
    mount.appendChild(overlay);
    photoCache.fetch(info.mediaId, info.keyframeId || null, "medium").then((res) => {
      imgWrap.replaceWith(
        res.dataUrl
          ? el("img", { class: "lightbox-img", src: res.dataUrl, alt: info.title || "Photo" })
          : el("div", {
              class: "notice",
              text: info.externalUrl
                ? "Stored externally (click Open External above to view)."
                : "Image preview unavailable.",
            })
      );
    });
  }

  function renderBoxInspector(root, box, opts) {
    const options = opts || {};
    const photoCache = options.photoCache || createPhotoCache();
    let itemFilter = "";
    let statusMsg = "";
    let statusErr = "";
    let busy = false;
    let currentBox = box;

    function draw() {
      root.replaceChildren();
      if (!currentBox) {
        root.appendChild(el("div", { class: "notice", text: "Waiting for box data..." }));
        reportSize();
        return;
      }
      if (currentBox.error) {
        root.appendChild(el("div", { class: "notice error", text: currentBox.error }));
        reportSize();
        return;
      }

      const wrap = el("div", { class: "stack" });

      if (options.onBack) {
        wrap.appendChild(
          el(
            "div",
            { class: "row-between" },
            el("button", {
              class: "btn sm",
              type: "button",
              text: "← Back to Search Results",
              onClick: options.onBack,
            }),
            el("span", { class: "small muted", text: "Box Inspector" })
          )
        );
      }

      const label = currentBox.box_number ? "#" + currentBox.box_number : currentBox.short_code || "Box";
      const pills = [
        el("span", { class: statusPillClass(currentBox.status), text: formatStatus(currentBox.status) }),
      ];
      if (currentBox.category_room) {
        pills.push(el("span", { class: "pill", text: currentBox.category_room }));
      }
      if (currentBox.is_fragile) {
        pills.push(el("span", { class: "pill danger", text: "Fragile" }));
      }
      if (currentBox.is_priority) {
        pills.push(el("span", { class: "pill accent", text: "Priority" }));
      }

      const actions = [];
      if (currentBox.url) {
        actions.push(
          el("button", {
            class: "btn primary sm",
            type: "button",
            text: "Open in Boxes ↗",
            onClick: () => openLink(currentBox.url),
          })
        );
      }

      const headerCard = el(
        "div",
        { class: "card stack" },
        el(
          "div",
          { class: "row-between" },
          el(
            "div",
            { class: "row", style: "flex:1; min-width: 200px;" },
            el("div", { class: "box-badge", text: label }),
            el(
              "div",
              { class: "stack", style: "gap:4px; min-width:0;" },
              el("h1", { class: "title", text: currentBox.title || "Untitled Box" }),
              el("div", { class: "row" }, pills)
            )
          ),
          el("div", { class: "row" }, actions)
        )
      );

      // Location + quick status bar
      const locText = currentBox.location_path || "Unassigned location";
      const statusSelect = el(
        "select",
        {
          class: "select",
          "aria-label": "Box status",
          disabled: busy,
          onChange: async (e) => {
            const newStatus = e.target.value;
            if (!newStatus || newStatus === currentBox.status) return;
            busy = true;
            statusMsg = "";
            statusErr = "";
            draw();
            try {
              const res = await callTool("upsert_box", {
                box_number: currentBox.box_number || undefined,
                short_code: currentBox.short_code || undefined,
                status: newStatus,
              });
              const updated = parseToolPayload(res);
              if (updated && updated.id) currentBox = updated;
              statusMsg = "Status updated to " + formatStatus(newStatus) + ".";
            } catch (err) {
              statusErr = err instanceof Error ? err.message : "Failed to update status.";
            } finally {
              busy = false;
              draw();
            }
          },
        },
        ["packing", "sealed", "in_storage", "moved", "unpacked"].map((st) => {
          const opt = el("option", { value: st, text: "Status: " + formatStatus(st) });
          if (st === currentBox.status) opt.selected = true;
          return opt;
        })
      );

      headerCard.appendChild(
        el(
          "div",
          { class: "location-bar" },
          el(
            "div",
            { class: "stack", style: "gap:2px;" },
            el("div", null, el("strong", { text: "Location: " }), locText),
            currentBox.position_hint
              ? el("div", { class: "small muted", text: "Spot: " + currentBox.position_hint })
              : null
          ),
          statusSelect
        )
      );

      if (currentBox.notes) {
        headerCard.appendChild(
          el("div", { class: "small muted" }, el("strong", { text: "Notes: " }), currentBox.notes)
        );
      }
      if (statusMsg) headerCard.appendChild(el("div", { class: "notice ok small", text: statusMsg }));
      if (statusErr) headerCard.appendChild(el("div", { class: "notice error small", text: statusErr }));

      wrap.appendChild(headerCard);

      // Items section
      const allItems = Array.isArray(currentBox.items) ? currentBox.items : [];
      const filteredItems = itemFilter
        ? allItems.filter((it) => {
            const hay = ((it.name || "") + " " + (it.color_details || "") + " " + (it.category || "")).toLowerCase();
            return hay.includes(itemFilter.toLowerCase());
          })
        : allItems;

      const itemsCard = el("div", { class: "card stack" });
      const itemsHeader = el(
        "div",
        { class: "row-between" },
        el("h2", { class: "section-title", style: "margin:0;", text: "Items (" + allItems.length + ")" })
      );
      if (allItems.length > 5) {
        itemsHeader.appendChild(
          el("input", {
            class: "input",
            type: "search",
            placeholder: "Filter items...",
            value: itemFilter,
            onInput: (e) => {
              itemFilter = e.target.value;
              draw();
            },
          })
        );
      }
      itemsCard.appendChild(itemsHeader);

      if (filteredItems.length === 0) {
        itemsCard.appendChild(
          el("div", {
            class: "notice small",
            text: allItems.length === 0 ? "No items recorded in this box yet." : "No items match that filter.",
          })
        );
      } else {
        const list = el("div", { class: "item-list" });
        for (const it of filteredItems) {
          const metaParts = [];
          if (it.color_details) metaParts.push(it.color_details);
          if (it.category) metaParts.push(it.category);
          if (it.notes) metaParts.push(it.notes);
          list.appendChild(
            el(
              "div",
              { class: "item-row" },
              el(
                "div",
                null,
                el("div", { class: "item-name", text: it.name || "Unnamed item" }),
                metaParts.length
                  ? el("div", { class: "small muted", text: metaParts.join(" · ") })
                  : null
              ),
              el(
                "div",
                { class: "row" },
                it.quantity && it.quantity > 1
                  ? el("span", { class: "pill accent", text: "×" + it.quantity })
                  : null,
                it.source ? el("span", { class: "pill", text: it.source }) : null
              )
            )
          );
        }
        itemsCard.appendChild(list);
      }

      // Quick Add Item form
      const nameInput = el("input", {
        class: "input grow",
        type: "text",
        placeholder: "Add item (e.g. Green tablecloth)",
        disabled: busy,
      });
      const detailInput = el("input", {
        class: "input",
        style: "width: 150px;",
        type: "text",
        placeholder: "Color / details",
        disabled: busy,
      });
      const addForm = el(
        "form",
        {
          class: "add-form",
          onSubmit: async (e) => {
            e.preventDefault();
            const itemName = nameInput.value.trim();
            if (!itemName) return;
            busy = true;
            statusMsg = "";
            statusErr = "";
            draw();
            try {
              const ref = String(currentBox.box_number || currentBox.short_code || currentBox.id);
              await callTool("add_box_items", {
                box_ref: ref,
                items: [{ name: itemName, color_details: detailInput.value.trim() || undefined }],
                source: "manual",
              });
              const refreshed = await callTool("get_box", { box_ref: ref });
              const parsed = parseToolPayload(refreshed);
              if (parsed && parsed.id) currentBox = parsed;
              statusMsg = 'Added "' + itemName + '" to ' + label + ".";
            } catch (err) {
              statusErr = err instanceof Error ? err.message : "Failed to add item.";
            } finally {
              busy = false;
              draw();
            }
          },
        },
        nameInput,
        detailInput,
        el("button", { class: "btn primary sm", type: "submit", disabled: busy, text: "+ Add Item" })
      );
      itemsCard.appendChild(addForm);
      wrap.appendChild(itemsCard);

      // Media & Keyframes + Storage Wall Photos
      const mediaEntries = [];
      const boxMedia = Array.isArray(currentBox.media) ? currentBox.media : [];
      for (const m of boxMedia) {
        if (m.media_kind === "video" && Array.isArray(m.keyframes) && m.keyframes.length > 0) {
          for (const kf of m.keyframes.slice(0, 6)) {
            mediaEntries.push({
              mediaId: m.id,
              keyframeId: kf.id,
              title: "Video " + formatTimestamp(kf.timestamp_sec),
              badge: "Frame " + formatTimestamp(kf.timestamp_sec),
              caption: m.caption || "",
              transcript: m.transcript || "",
              visualNotes: kf.visual_notes || m.visual_notes || "",
              externalUrl: m.external_url || null,
              hasLocal: m.storage_mode === "local",
            });
          }
        } else {
          mediaEntries.push({
            mediaId: m.id,
            keyframeId: null,
            title: m.media_kind === "video" ? "Video" : "Box Photo",
            badge: m.media_kind === "video" ? "Video" : "Photo",
            caption: m.caption || "",
            transcript: m.transcript || "",
            visualNotes: m.visual_notes || "",
            externalUrl: m.external_url || null,
            hasLocal: m.storage_mode === "local" && Boolean(m.thumb_url || m.medium_url || m.file_url),
          });
        }
      }

      const spotted = Array.isArray(currentBox.spotted_in_location_photos)
        ? currentBox.spotted_in_location_photos
        : [];
      for (const sp of spotted) {
        if (!sp.media) continue;
        mediaEntries.push({
          mediaId: sp.media.id,
          keyframeId: null,
          title: "Storage Wall" + (sp.location_path ? " · " + sp.location_path : ""),
          badge: sp.position_hint ? "Wall · " + sp.position_hint : "Wall Photo",
          caption: sp.media.caption || "",
          transcript: sp.media.transcript || "",
          visualNotes: sp.media.visual_notes || "",
          externalUrl: sp.media.external_url || null,
          hasLocal: sp.media.storage_mode === "local",
        });
      }

      if (mediaEntries.length > 0) {
        const mediaCard = el(
          "div",
          { class: "card stack" },
          el("h2", { class: "section-title", style: "margin:0;", text: "Photos & Video Frames (" + mediaEntries.length + ")" })
        );
        const grid = el("div", { class: "media-grid" });
        mediaEntries.forEach((entry, idx) => {
          const thumbBox = el("div", {
            class: "media-thumb-wrap",
            onClick: () => renderLightbox(root, entry, photoCache),
          });
          if (entry.hasLocal) {
            const placeholder = el("span", { class: "small muted", text: idx < 6 ? "Loading..." : "Click to view" });
            thumbBox.appendChild(placeholder);
            if (idx < 6) {
              photoCache.fetch(entry.mediaId, entry.keyframeId, "thumb").then((res) => {
                if (res.dataUrl) {
                  thumbBox.replaceChildren(
                    el("img", { class: "media-thumb", src: res.dataUrl, alt: entry.title })
                  );
                } else {
                  placeholder.textContent = "Preview unavailable";
                }
                reportSize();
              });
            }
          } else {
            thumbBox.appendChild(
              el("span", {
                class: "small muted",
                text: entry.externalUrl ? "Google Photos ↗" : "Metadata only",
              })
            );
          }

          const body = el(
            "div",
            { class: "media-body" },
            el("div", { class: "row-between" }, el("span", { class: "pill", text: entry.badge })),
            entry.caption ? el("div", { class: "small clamp-2", text: entry.caption }) : null,
            entry.visualNotes
              ? el("div", { class: "small muted clamp-2", text: entry.visualNotes })
              : null
          );
          grid.appendChild(el("div", { class: "media-card" }, thumbBox, body));
        });
        mediaCard.appendChild(grid);
        wrap.appendChild(mediaCard);
      }

      root.appendChild(wrap);
      reportSize();
    }

    draw();
    return {
      update(nextBox) {
        currentBox = nextBox;
        statusMsg = "";
        statusErr = "";
        draw();
      },
    };
  }

  function boot(handlers) {
    window.addEventListener("message", (event) => {
      let msg = event.data;
      if (typeof msg === "string") {
        try {
          msg = JSON.parse(msg);
        } catch (_) {
          return;
        }
      }
      if (!msg || typeof msg !== "object" || msg.jsonrpc !== "2.0") return;

      // Response to our request
      if (msg.id !== undefined && !msg.method) {
        const entry = pending.get(msg.id);
        if (!entry) return;
        pending.delete(msg.id);
        if (msg.error) entry.reject(new Error(msg.error.message || "RPC error"));
        else entry.resolve(msg.result);
        return;
      }

      // Incoming request from host
      if (msg.id !== undefined && msg.method) {
        if (msg.method === "ping" || msg.method === "ui/resource-teardown") {
          postToHost({ jsonrpc: "2.0", id: msg.id, result: {} });
        }
        return;
      }

      // Incoming notification from host
      switch (msg.method) {
        case "ui/notifications/host-context-changed":
          applyHostContext(msg.params);
          break;
        case "ui/notifications/tool-input":
        case "ui/notifications/tool-input-partial":
          if (handlers.onToolInput) handlers.onToolInput(msg.params && msg.params.arguments);
          break;
        case "ui/notifications/tool-result":
          if (handlers.onToolResult) handlers.onToolResult(parseToolPayload(msg.params), msg.params);
          break;
        case "ui/notifications/tool-cancelled":
          if (handlers.onCancelled) handlers.onCancelled(msg.params && msg.params.reason);
          break;
      }
    });

    if (typeof ResizeObserver !== "undefined") {
      const ro = new ResizeObserver(() => reportSize());
      const appNode = document.getElementById("app");
      if (appNode) ro.observe(appNode);
    }

    request("ui/initialize", {
      protocolVersion: PROTOCOL_VERSION,
      appInfo: { name: "moving-management", version: "0.1.0" },
      appCapabilities: {},
    })
      .then((res) => {
        initialized = true;
        if (res && typeof res === "object") {
          hostCapabilities = res.hostCapabilities || {};
          applyHostContext(res.hostContext);
        }
        notify("ui/notifications/initialized", {});
        reportSize();
      })
      .catch(() => {
        // Standalone preview outside an MCP host still renders cleanly
        reportSize();
      });
  }

  window.MovingApp = {
    el,
    boot,
    callTool,
    openLink,
    reportSize,
    parseToolPayload,
    extractImageDataUrl,
    statusPillClass,
    dispositionPillClass,
    formatStatus,
    createPhotoCache,
    renderLightbox,
    renderBoxInspector,
    isInitialized: () => initialized,
    hostCapabilities: () => hostCapabilities,
  };
})();
"""

_BOX_CARD_SCRIPT = r"""
(function () {
  const { el, boot, reportSize, createPhotoCache, renderBoxInspector } = window.MovingApp;
  const root = document.getElementById("app");
  const photoCache = createPhotoCache();
  let inspector = null;

  root.replaceChildren(el("div", { class: "notice", text: "Loading box details..." }));

  boot({
    onToolInput(args) {
      if (inspector) return;
      const ref = args && args.box_ref ? " #" + args.box_ref : "";
      root.replaceChildren(el("div", { class: "notice", text: "Loading box" + ref + "..." }));
      reportSize();
    },
    onToolResult(data) {
      if (!inspector) {
        inspector = renderBoxInspector(root, data, { photoCache });
      } else {
        inspector.update(data);
      }
    },
    onCancelled(reason) {
      root.replaceChildren(
        el("div", { class: "notice error", text: reason || "Box lookup was cancelled." })
      );
      reportSize();
    },
  });
})();
"""

_SEARCH_BOARD_SCRIPT = r"""
(function () {
  const {
    el,
    boot,
    callTool,
    openLink,
    reportSize,
    parseToolPayload,
    statusPillClass,
    dispositionPillClass,
    formatStatus,
    createPhotoCache,
    renderLightbox,
    renderBoxInspector,
  } = window.MovingApp;

  const root = document.getElementById("app");
  const photoCache = createPhotoCache();

  let state = {
    query: "",
    data: null,
    tab: "all",
    searching: false,
    error: "",
    selectedBox: null,
    loadingBoxRef: "",
  };

  async function runSearch(query) {
    const q = query.trim();
    if (!q) return;
    state.query = q;
    state.searching = true;
    state.error = "";
    state.selectedBox = null;
    draw();
    try {
      const res = await callTool("search_inventory", { query: q });
      state.data = parseToolPayload(res);
    } catch (err) {
      state.error = err instanceof Error ? err.message : "Search failed.";
    } finally {
      state.searching = false;
      draw();
    }
  }

  async function openBox(boxRef) {
    state.loadingBoxRef = String(boxRef);
    state.error = "";
    draw();
    try {
      const res = await callTool("get_box", { box_ref: String(boxRef) });
      state.selectedBox = parseToolPayload(res);
    } catch (err) {
      state.error = err instanceof Error ? err.message : "Failed to load box.";
    } finally {
      state.loadingBoxRef = "";
      draw();
    }
  }

  function draw() {
    root.replaceChildren();

    if (state.selectedBox) {
      renderBoxInspector(root, state.selectedBox, {
        photoCache,
        onBack: () => {
          state.selectedBox = null;
          draw();
        },
      });
      return;
    }

    const wrap = el("div", { class: "stack" });

    // Top live search bar
    const searchInput = el("input", {
      class: "input",
      style: "flex: 1 1 200px;",
      type: "search",
      placeholder: "Search boxes, items, visual notes, donated/sold...",
      value: state.query,
      disabled: state.searching,
    });
    const searchBar = el(
      "form",
      {
        class: "card row",
        onSubmit: (e) => {
          e.preventDefault();
          runSearch(searchInput.value);
        },
      },
      searchInput,
      el("button", {
        class: "btn primary",
        type: "submit",
        disabled: state.searching,
        text: state.searching ? "Searching..." : "Search",
      })
    );
    wrap.appendChild(searchBar);

    if (state.error) {
      wrap.appendChild(el("div", { class: "notice error", text: state.error }));
    }
    if (state.loadingBoxRef) {
      wrap.appendChild(el("div", { class: "notice", text: "Loading Box #" + state.loadingBoxRef + "..." }));
    }

    if (!state.data) {
      wrap.appendChild(
        el("div", {
          class: "notice",
          text: state.searching
            ? 'Searching inventory for "' + state.query + '"...'
            : "Waiting for search results...",
        })
      );
      root.appendChild(wrap);
      reportSize();
      return;
    }

    const boxes = Array.isArray(state.data.boxes) ? state.data.boxes : [];
    const media = Array.isArray(state.data.media) ? state.data.media : [];
    const dispositions = Array.isArray(state.data.dispositions) ? state.data.dispositions : [];
    const total = boxes.length + media.length + dispositions.length;

    // Filter tabs
    const tabDefs = [
      { id: "all", label: "All (" + total + ")" },
      { id: "boxes", label: "Boxes (" + boxes.length + ")" },
      { id: "media", label: "Photos & Notes (" + media.length + ")" },
      { id: "dispositions", label: "Donated / Sold (" + dispositions.length + ")" },
    ];
    wrap.appendChild(
      el(
        "div",
        { class: "tabs" },
        tabDefs.map((t) =>
          el("button", {
            class: "tab" + (state.tab === t.id ? " active" : ""),
            type: "button",
            text: t.label,
            onClick: () => {
              state.tab = t.id;
              draw();
            },
          })
        )
      )
    );

    if (total === 0) {
      wrap.appendChild(
        el("div", {
          class: "notice",
          text: 'No text matches for "' + (state.data.query || state.query) + '". Try visually scanning box photos or keyframes.',
        })
      );
      root.appendChild(wrap);
      reportSize();
      return;
    }

    // Boxes section
    if ((state.tab === "all" || state.tab === "boxes") && boxes.length > 0) {
      const section = el("div", { class: "stack", style: "gap:8px;" });
      if (state.tab === "all") section.appendChild(el("h2", { class: "section-title", style: "margin:0;", text: "Matching Boxes" }));
      const grid = el("div", { class: "result-grid" });
      for (const b of boxes) {
        const ref = b.box_number || b.short_code || b.id;
        const label = b.box_number ? "#" + b.box_number : b.short_code || "Box";
        const chips = Array.isArray(b.matched_items) ? b.matched_items : [];
        const card = el(
          "div",
          {
            class: "result-card clickable",
            onClick: () => openBox(ref),
          },
          el(
            "div",
            { class: "row-between" },
            el(
              "div",
              { class: "row", style: "min-width:0; flex:1;" },
              el("div", { class: "box-badge sm", text: label }),
              el(
                "div",
                { style: "min-width:0;" },
                el("div", { style: "font-weight:700;", text: b.title || "Untitled Box" }),
                b.category_room ? el("div", { class: "small muted", text: b.category_room }) : null
              )
            ),
            el("span", { class: statusPillClass(b.status), text: formatStatus(b.status) })
          ),
          b.location_path || b.position_hint
            ? el("div", {
                class: "small muted",
                text: [b.location_path, b.position_hint].filter(Boolean).join(" · "),
              })
            : null,
          chips.length
            ? el(
                "div",
                { class: "row" },
                chips.map((name) => el("span", { class: "pill accent", text: name }))
              )
            : null,
          el(
            "div",
            { class: "row-between", style: "margin-top:auto; padding-top:4px;" },
            el("span", { class: "small muted", text: "Click to inspect box →" }),
            b.url
              ? el("button", {
                  class: "btn sm",
                  type: "button",
                  text: "Open ↗",
                  onClick: (e) => {
                    e.stopPropagation();
                    openLink(b.url);
                  },
                })
              : null
          )
        );
        grid.appendChild(card);
      }
      section.appendChild(grid);
      wrap.appendChild(section);
    }

    // Media / Visual Notes / Transcripts section
    if ((state.tab === "all" || state.tab === "media") && media.length > 0) {
      const section = el("div", { class: "stack", style: "gap:8px;" });
      if (state.tab === "all") {
        section.appendChild(el("h2", { class: "section-title", style: "margin:0;", text: "Photos, Transcripts & Visual Notes" }));
      }
      const grid = el("div", { class: "result-grid" });
      for (const m of media) {
        const boxLabel = m.box_number ? "Box #" + m.box_number : m.scope || "Media";
        const snippet = m.visual_notes || m.transcript || m.caption || "Matched media record";
        const card = el(
          "div",
          { class: "result-card" },
          el(
            "div",
            { class: "row-between" },
            el("span", { class: "pill blue", text: boxLabel }),
            el("span", { class: "pill", text: m.media_kind || "photo" })
          ),
          m.caption ? el("div", { style: "font-weight:600;", text: m.caption }) : null,
          el("div", { class: "small muted clamp-2", text: snippet }),
          el(
            "div",
            { class: "row", style: "margin-top:auto; padding-top:4px;" },
            el("button", {
              class: "btn sm",
              type: "button",
              text: "View Photo",
              onClick: () =>
                renderLightbox(
                  root,
                  {
                    mediaId: m.id,
                    title: boxLabel,
                    caption: m.caption || "",
                    transcript: m.transcript || "",
                    visualNotes: m.visual_notes || "",
                    externalUrl: m.external_url || null,
                  },
                  photoCache
                ),
            }),
            m.box_number
              ? el("button", {
                  class: "btn primary sm",
                  type: "button",
                  text: "Inspect Box #" + m.box_number,
                  onClick: () => openBox(m.box_number),
                })
              : null
          )
        );
        grid.appendChild(card);
      }
      section.appendChild(grid);
      wrap.appendChild(section);
    }

    // Donated / Sold section
    if ((state.tab === "all" || state.tab === "dispositions") && dispositions.length > 0) {
      const section = el("div", { class: "stack", style: "gap:8px;" });
      if (state.tab === "all") {
        section.appendChild(el("h2", { class: "section-title", style: "margin:0;", text: "Donated / Sold / Other" }));
      }
      const grid = el("div", { class: "result-grid" });
      for (const d of dispositions) {
        const meta = [d.color_details, d.recipient_or_buyer, d.location_path].filter(Boolean).join(" · ");
        grid.appendChild(
          el(
            "div",
            { class: "result-card" },
            el(
              "div",
              { class: "row-between" },
              el("strong", { text: d.name || "Item" }),
              el("span", { class: dispositionPillClass(d.disposition), text: formatStatus(d.disposition) })
            ),
            meta ? el("div", { class: "small muted", text: meta }) : null,
            d.notes ? el("div", { class: "small", text: d.notes }) : null
          )
        );
      }
      section.appendChild(grid);
      wrap.appendChild(section);
    }

    root.appendChild(wrap);
    reportSize();
  }

  draw();

  boot({
    onToolInput(args) {
      if (args && typeof args.query === "string") {
        state.query = args.query;
        state.searching = true;
        draw();
      }
    },
    onToolResult(data) {
      state.searching = false;
      state.error = "";
      state.selectedBox = null;
      state.data = data;
      if (data && typeof data.query === "string") {
        state.query = data.query;
      }
      draw();
    },
    onCancelled(reason) {
      state.searching = false;
      state.error = reason || "Search was cancelled.";
      draw();
    },
  });
})();
"""


def _wrap_html(title: str, app_script: str) -> str:
    return (
        "<!doctype html>\n"
        '<html lang="en">\n'
        "<head>\n"
        '<meta charset="utf-8">\n'
        '<meta name="viewport" content="width=device-width, initial-scale=1">\n'
        f"<title>{title}</title>\n"
        f"<style>{_SHARED_CSS}</style>\n"
        "</head>\n"
        "<body>\n"
        '<div id="app"></div>\n'
        f"<script>{_SHARED_JS}</script>\n"
        f"<script>{app_script}</script>\n"
        "</body>\n"
        "</html>\n"
    )


def render_box_card_html() -> str:
    """Return the self-contained MCP App HTML document for the Box Inspector Card."""
    return _wrap_html("Moving Box Inspector", _BOX_CARD_SCRIPT)


def render_search_results_html() -> str:
    """Return the self-contained MCP App HTML document for the Search Results Board."""
    return _wrap_html("Moving Inventory Search", _SEARCH_BOARD_SCRIPT)
