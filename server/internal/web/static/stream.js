// The server's news. EventSource comes back by itself after a dropped connection, but gives
// up on any other answer, such as a proxy's 502 while the server is updated. This tries again
// then, ever more slowly, and only while the page is in view.
export function createStream(url) {
  const heard = new Map(); // functions by the name of their event
  let es = null, wait = 1000, timer = 0;
  const hear = (name) => es.addEventListener(name, (e) => heard.get(name).forEach((fn) => fn(e)));
  function start() {
    clearTimeout(timer); timer = 0;
    es = new EventSource(url);
    heard.forEach((_, name) => hear(name));
    es.addEventListener("open", () => { wait = 1000; });
    es.addEventListener("error", () => {
      if (es.readyState !== EventSource.CLOSED || document.hidden || timer) return;
      timer = setTimeout(start, wait);
      wait = Math.min(wait * 2, 60000);
    });
  }
  document.addEventListener("visibilitychange", () => { if (!document.hidden && es?.readyState === EventSource.CLOSED) start(); });
  return {
    start,
    // fn hears an event of the server, or "open" and "error" of the connection.
    on(name, fn) {
      if (heard.has(name)) { heard.get(name).push(fn); return; }
      heard.set(name, [fn]);
      if (es) hear(name);
    },
  };
}
