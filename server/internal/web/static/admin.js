// Shows how the jobs are getting on without a reload, and without touching the key field.
import { createStream } from "/static/stream.js";

let busy = false, again = false;
async function renew() {
  if (busy) { again = true; return; }
  busy = true;
  try {
    const r = await fetch("/admin", { credentials: "same-origin" });
    if (r.ok) {
      const next = new DOMParser().parseFromString(await r.text(), "text/html").getElementById("jobs");
      const now = document.getElementById("jobs"), open = [...now.querySelectorAll("details")].map((d) => d.open);
      if (next) {
        next.querySelectorAll("details").forEach((d, i) => (d.open = !!open[i]));
        now.replaceWith(next);
      }
    }
  } finally { busy = false; }
  if (again) { again = false; renew(); }
}
const news = createStream("/web/api/v1/events");
let lost = false;
news.on("jobs", renew);
news.on("error", () => (lost = true));
news.on("open", () => { if (lost) renew(); lost = false; });
news.start();
