// Notes, photos and videos of a place, in the details panel. Text goes in by
// textContent only; pictures and videos come from this server.
const API = "/web/api/v1";

// Large files go up in pieces, so a lost connection costs one piece, not the whole file.
async function upload(placeId, file, noteId, visibility, { post, send }, progress) {
  const up = await post(`/places/${placeId}/uploads`, { size: file.size, noteId, visibility });
  try {
    let offset = up.offset, failed = 0;
    while (offset < file.size) {
      try {
        const r = await send("PUT", `/uploads/${up.id}?offset=${offset}`, file.slice(offset, offset + up.chunkSize));
        offset = r.offset;
        failed = 0;
      } catch (e) {
        if (e.status === 409 && e.body.offset > offset) { offset = e.body.offset; continue; } // it did arrive
        if ((e.status && e.status < 500 && e.status !== 429) || ++failed > 5) throw e;
        await new Promise((ok) => setTimeout(ok, 1000 * 2 ** failed));
      }
      progress(offset / file.size);
    }
    progress(1);
    for (let tries = 0; ; tries++) {
      try { return await send("POST", `/uploads/${up.id}/finish`); } catch (e) {
        if ((e.status && e.status < 500) || e.status === 500 || tries > 8) throw e;
        await new Promise((ok) => setTimeout(ok, 3000)); // a long video can take a moment
      }
    }
  } catch (e) {
    if (e.status !== 415) send("DELETE", `/uploads/${up.id}`).catch(() => {}); // a refused file is gone already
    throw e;
  }
}

// The server can't decode video, so the browser draws the preview picture, from the
// cleaned video. Without one (a format this browser can't play) the video just has none.
async function poster(media, { send }) {
  const v = document.createElement("video");
  v.muted = true; v.preload = "auto"; v.src = `${API}/media/${media.id}`;
  try {
    await new Promise((ok, no) => { v.onloadeddata = ok; v.onerror = no; setTimeout(no, 20000); });
    await new Promise((ok, no) => { v.onseeked = ok; v.onerror = no; v.currentTime = Math.min(0.5, (v.duration || 0) / 2); setTimeout(ok, 5000); });
    const scale = Math.min(1, 960 / Math.max(v.videoWidth, v.videoHeight));
    const c = document.createElement("canvas");
    c.width = Math.round(v.videoWidth * scale); c.height = Math.round(v.videoHeight * scale);
    c.getContext("2d").drawImage(v, 0, 0, c.width, c.height);
    const blob = await new Promise((ok) => c.toBlob(ok, "image/jpeg", 0.85));
    if (blob) await send("PUT", `/media/${media.id}/thumb`, blob);
  } catch { /* no preview */ } finally { v.removeAttribute("src"); v.load(); }
}

export function contributions(placeId, { get, post, el }) {
  const send = async (method, path, body) => {
    const headers = body instanceof Blob ? { "Content-Type": "application/octet-stream" } : { "Content-Type": "application/json" };
    const r = await fetch(API + path, { method, headers, credentials: "same-origin", body: body && !(body instanceof Blob) ? JSON.stringify(body) : body });
    if (r.status === 204) return null;
    const answer = await r.json().catch(() => ({}));
    if (!r.ok) throw Object.assign(new Error(answer.error || r.statusText || "error " + r.status), { status: r.status, body: answer });
    return answer;
  };
  const list = el("div"), status = el("p", { class: "sub", role: "status" });
  const section = el("section", { class: "contributions" }, el("h3", { text: "Notes, photos and videos" }), list, form(), status);
  let admin = false;

  const button = (text, act) => { const b = el("button", { type: "button", class: "textbtn", text }); b.addEventListener("click", act); return b; };
  const attempt = async (act) => { try { status.textContent = ""; await act(); await load(); } catch (e) { status.textContent = "That didn't work: " + e.message; } };

  function choice(value = "everyone") {
    const s = el("select", { "aria-label": "Who can see this" }, el("option", { value: "everyone", text: "Everyone on this server" }), el("option", { value: "me", text: "Only me" }));
    s.value = value;
    return s;
  }

  function form() {
    const text = el("textarea", { rows: "2", maxlength: "2000", placeholder: "Add a note", "aria-label": "Note" });
    const files = el("input", { type: "file", multiple: "", accept: "image/jpeg,image/png,image/webp,video/mp4,video/quicktime,video/webm", "aria-label": "Photos and videos" });
    const who = choice(), add = el("button", { class: "btn small primary", type: "submit", text: "Add" });
    const f = el("form", {}, text, files, el("div", { class: "row" }, who, add));
    f.addEventListener("submit", async (e) => {
      e.preventDefault();
      const words = text.value.trim(), chosen = [...files.files], visibility = who.value;
      if (!words && !chosen.length) return;
      add.disabled = true;
      const failed = [];
      try {
        const note = words ? await post(`/places/${placeId}/notes`, { text: words, visibility }) : null;
        text.value = "";
        for (const [i, file] of chosen.entries()) {
          const label = chosen.length > 1 ? `file ${i + 1} of ${chosen.length}` : "file";
          try {
            const m = await upload(placeId, file, note?.id, visibility, { post, send }, (p) => {
              status.textContent = p < 1 ? `Sending ${label}: ${Math.floor(p * 100)}%` : `Preparing ${label}…`;
            });
            if (m.type.startsWith("video/")) await poster(m, { send });
          } catch (err) { failed.push(`${file.name}: ${err.message}`); }
        }
        files.value = "";
        status.textContent = failed.length ? "Not added: " + failed.join("; ") : "";
      } catch (err) { status.textContent = "That didn't work: " + err.message; }
      add.disabled = false;
      load().catch(() => {});
    });
    return f;
  }

  function showMedia(items) {
    const box = el("div", { class: "photos" });
    for (const m of items) {
      const src = `${API}/media/${m.id}`, video = m.type.startsWith("video/");
      let shown;
      if (video) {
        shown = el("video", { src, controls: "", preload: "none", playsinline: "" });
        if (m.hasThumb) shown.poster = src + "/thumb"; else shown.preload = "metadata";
      } else shown = el("a", { href: src, target: "_blank", rel: "noopener" }, el("img", { src: src + "/thumb", alt: "Photo by " + m.author, loading: "lazy" }));
      const by = el("figcaption", { class: "sub", text: [m.noteId ? null : m.author, m.noteId ? null : m.createdAt.slice(0, 10), m.visibility === "me" ? "only you" : null].filter(Boolean).join(" · ") });
      if (m.mine || admin) by.append(" ", button("Delete", () => { if (confirm(video ? "Delete this video?" : "Delete this photo?")) attempt(() => send("DELETE", "/media/" + m.id)); }));
      box.append(el("figure", {}, shown, by));
    }
    return box;
  }

  function showNote(n) {
    const box = el("div", { class: "review" });
    const head = el("div", { class: "sub" }, el("strong", { text: n.author }), " · " + n.createdAt.slice(0, 10) + (n.updatedAt !== n.createdAt ? " (edited)" : "") + (n.visibility === "me" ? " · only you" : ""));
    const body = el("p", { text: n.text });
    if (n.mine) head.append(" ", button("Edit", () => {
      const text = el("textarea", { rows: "3", maxlength: "2000", "aria-label": "Note" }), who = choice(n.visibility);
      text.value = n.text;
      const save = button("Save", () => attempt(() => send("PATCH", "/notes/" + n.id, { text: text.value, visibility: who.value })));
      body.replaceWith(el("div", { class: "edit" }, text, el("div", { class: "row" }, who, save, button("Cancel", () => box.replaceWith(showNote(n))))));
    }));
    if (n.mine || admin) head.append(" ", button("Delete", () => {
      if (confirm(n.media.length ? "Delete this note and its photos and videos?" : "Delete this note?")) attempt(() => send("DELETE", "/notes/" + n.id));
    }));
    box.append(head, body);
    if (n.media.length) box.append(showMedia(n.media));
    return box;
  }

  async function load() {
    const c = await get(`/places/${placeId}/contributions`);
    admin = c.admin;
    list.replaceChildren(...c.notes.map(showNote), ...(c.media.length ? [showMedia(c.media)] : []));
  }

  // The server says when something changed; don't throw away a note being edited.
  const changed = (e) => {
    if (!section.isConnected) { removeEventListener("contributions", changed); return; }
    if (e.detail.placeId === placeId && !list.querySelector(".edit")) load().catch(() => {});
  };
  addEventListener("contributions", changed);
  load().catch((e) => { status.textContent = "Couldn't load notes: " + e.message; });
  return section;
}
