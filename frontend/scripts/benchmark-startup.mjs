// Run after npm run build. Only production assets and synthetic RPC data are served.
import { createServer } from "node:http";
import { spawn } from "node:child_process";
import { readFileSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, dirname, resolve, basename } from "node:path";
import { fileURLToPath } from "node:url";
import { once } from "node:events";

function fixture() {
  const round = Number(location.search.slice(1));
  const language = round < 2 ? "en" : "vi";
  localStorage.setItem("dezuxk.language_hint", language);
  const calls = [],
    errors = [];
  window.onerror = (msg) => errors.push(String(msg));
  let socket, readyMs, connectedMs;
  window.WebSocket = class {
    static OPEN = 1;
    readyState = 1;
    constructor() {
      socket = this;
      setTimeout(() => {
        connectedMs = performance.now();
        this.onopen?.();
      }, 5);
    }
    close() {
      this.readyState = 3;
    }
    send(raw) {
      const { action, id } = JSON.parse(raw);
      calls.push(action);
      const data =
        action === "preferences:get"
          ? { language, theme: "dark", onboarding_completed: true, workspace_root: "" }
          : {
              runtime: { uptime_seconds: 20 },
              mode: "server",
              specs: [],
              binaries: [],
              providers: [],
              builtins: [],
              custom: [],
              links: [],
              messages: [],
              approvals: [],
              dirs: [],
              paths: {},
              projects: [],
              skills: [],
              rules: [],
              conversations: [],
            };
      setTimeout(
        () =>
          this.onmessage?.({ data: JSON.stringify({ type: "response", id, success: true, data }) }),
        10
      );
    }
  };
  const interval = setInterval(() => {
    const btn = document.querySelector(".agent-bot-btn");
    if (btn && !btn.disabled && connectedMs) {
      readyMs = performance.now();
      clearInterval(interval);
    }
  }, 5);
  setTimeout(async () => {
    clearInterval(interval);
    const btn = document.querySelector(".agent-bot-btn");
    const resources = performance
      .getEntriesByType("resource")
      .filter((r) => r.name.includes("/assets/"));
    const result = {
      language,
      round,
      connectedMs,
      readyMs,
      lang: document.documentElement.lang,
      agent: btn?.ariaExpanded,
      requests: calls.splice(0),
      bytes: resources.reduce((sum, r) => sum + r.decodedBodySize, 0),
      network: resources.reduce((sum, r) => sum + r.transferSize, 0),
      errors,
    };
    if (round % 2) btn?.click();
    socket?.onclose?.({});
    await new Promise((r) => setTimeout(r, 2400));
    result.reconnect = calls;
    result.agentAfter = btn?.ariaExpanded;
    await fetch("/result", { method: "POST", body: JSON.stringify(result) });
    if (round < 3) location.search = "?" + (round + 1);
  }, 1600);
}

const dist = fileURLToPath(new URL("../dist/", import.meta.url));
const html = readFileSync(join(dist, "index.html"), "utf8").replace(
  "<head>",
  "<head><script>(" + fixture.toString() + ")()</script>"
);
const profile = mkdtempSync(join(tmpdir(), "dz-startup-"));
const server = createServer((req, res) => {
  const path = new URL(req.url, "http://localhost").pathname;
  if (path === "/result" && req.method === "POST") {
    let body = "";
    req.on("data", (chunk) => (body += chunk));
    req.on("end", () => {
      const item = JSON.parse(body);
      console.log(JSON.stringify(item));
      if (
        !item.readyMs ||
        item.agent !== "true" ||
        item.errors.length ||
        item.lang !== item.language ||
        !item.reconnect.length
      )
        process.exitCode = 1;
      res.end();
      if (item.round === 3) finish();
    });
  } else if (path === "/") {
    res.setHeader("content-type", "text/html");
    res.end(html);
  } else if (path === "/runtime-config.json") {
    res.end(JSON.stringify({ ws_url: "ws://127.0.0.1/mock" }));
  } else if (/^\/assets\/[\w.-]+\.(js|css|woff2)$/.test(path)) {
    res.setHeader(
      "content-type",
      path.endsWith(".js") ? "text/javascript" : path.endsWith(".css") ? "text/css" : "font/woff2"
    );
    res.setHeader("cache-control", "max-age=3600");
    res.end(readFileSync(join(dist, path)));
  } else {
    res.writeHead(404);
    res.end();
  }
});
server.listen(0, "127.0.0.1");
await once(server, "listening");
const edge = spawn(
  process.env.EDGE_PATH || "C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe",
  [
    "--headless=new",
    "--no-first-run",
    "--disable-background-networking",
    "--user-data-dir=" + profile,
    "http://127.0.0.1:" + server.address().port + "/?0",
  ],
  { windowsHide: true, stdio: "ignore" }
);
const timer = setTimeout(() => {
  process.exitCode = 1;
  finish();
}, 45000);
function finish() {
  clearTimeout(timer);
  server.close();
  edge.kill();
}
await once(edge, "exit");
clearTimeout(timer);
server.close();
if (dirname(resolve(profile)) !== resolve(tmpdir()) || !basename(profile).startsWith("dz-startup-"))
  throw new Error("unexpected temporary profile path");
rmSync(profile, { recursive: true, force: true, maxRetries: 8, retryDelay: 300 });
